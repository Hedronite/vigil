package augurdoc

import (
	"cmp"
	"sort"
	"time"

	"github.com/Hedronite/vigil/internal/exitcode"
	"github.com/Hedronite/vigil/internal/reasons"
)

// Entry is the verdicts[] entry Augur contributes, in the summary's key order.
type Entry struct {
	Source     string   `json:"source"`
	State      string   `json:"state"`
	Severity   string   `json:"severity"`
	Reasons    []string `json:"reasons"`
	ObservedAt string   `json:"observed_at"`
}

// Block is the augur{} content, in the block schema's key order.
type Block struct {
	APIVersion         string        `json:"apiVersion"`
	GeneratedAt        string        `json:"generated_at"`
	PolicySHA256       string        `json:"policy_sha256"`
	Watchdog           BlockWatchdog `json:"watchdog"`
	AlertmanagerLastOK *string       `json:"alertmanager_last_ok"`
	Counts             Counts        `json:"counts"`
	Alerts             []BlockAlert  `json:"alerts"`
	Omitted            int           `json:"omitted"`
}

// BlockWatchdog is the heartbeat state.
type BlockWatchdog struct {
	Seen     bool    `json:"seen"`
	LastSeen *string `json:"last_seen"`
}

// Counts partition every alert in the verdict by its effect on overall:
// total = raising.RED + raising.YELLOW + expected + suppressed.
type Counts struct {
	Total      int     `json:"total"`
	Raising    Raising `json:"raising"`
	Expected   int     `json:"expected"`
	Suppressed int     `json:"suppressed"`
}

// Raising counts the alerts that can raise overall, by severity.
type Raising struct {
	Red    int `json:"RED"`
	Yellow int `json:"YELLOW"`
}

// BlockAlert is one raising alert as the block carries it.
type BlockAlert struct {
	Name     string   `json:"name"`
	Host     string   `json:"host"`
	Target   string   `json:"target,omitempty"`
	Severity string   `json:"severity"`
	StartsAt string   `json:"starts_at"`
	RuleID   *string  `json:"rule_id"`
	Replicas []string `json:"replicas"`
	Reasons  []string `json:"reasons"`
}

// Project returns the entry and the block for a decoded verdict. stale is
// Vigil's own judgement of the file and the only thing about the entry Vigil
// decides: the severity and the reasons are Augur's, unchanged, and a stale
// file keeps the colour it published.
//
// The block is a bounded projection, not a mirror: the verdict file stays the
// source of truth. The counts cover every alert, the alert list carries the
// raising ones only, and omitted says how many raising alerts the cap left out.
func Project(doc *Document, stale bool) (Entry, Block) {
	state := reasons.StateOK
	if stale {
		state = reasons.StateStale
	}
	entry := Entry{
		Source:     Source,
		State:      state,
		Severity:   doc.Overall,
		Reasons:    nonNil(doc.Reasons),
		ObservedAt: stamp(doc.GeneratedAt),
	}
	block := Block{
		APIVersion:   BlockVersion,
		GeneratedAt:  stamp(doc.GeneratedAt),
		PolicySHA256: doc.PolicySHA256,
		Watchdog: BlockWatchdog{
			Seen:     doc.Watchdog.Seen,
			LastSeen: stampPtr(doc.Watchdog.LastSeen),
		},
	}
	if len(doc.Sources) > 0 {
		block.AlertmanagerLastOK = stampPtr(doc.Sources[0].LastOK)
	}
	raising := make([]Alert, 0, len(doc.Alerts))
	block.Counts, raising = partition(doc.Alerts, raising)
	sortAlerts(raising)
	raising = raising[:min(len(raising), MaxAlerts)]
	block.Alerts = make([]BlockAlert, 0, len(raising))
	for _, alert := range raising {
		block.Alerts = append(block.Alerts, blockAlert(alert))
	}
	// The counts are exact over every alert, so omitted follows from them: the
	// raising alerts the cap left out, and nothing else.
	block.Omitted = block.Counts.Raising.Red + block.Counts.Raising.Yellow - len(block.Alerts)
	return entry, block
}

// partition counts every alert by its effect on overall and appends the ones
// that raise to raising. The four columns always sum to total: an alert that is
// neither expected nor suppressed raises, and a GREEN one in that position
// counts as YELLOW, the fail-closed reading of a case policy does not produce.
//
// A raising alert joins the list at its effective severity, before the sort and
// the cap, so the order and the cut see what the block will publish. Left GREEN,
// it would compare equal to YELLOW and the file's own order would decide which
// alerts the cap keeps.
func partition(alerts []Alert, raising []Alert) (Counts, []Alert) {
	counts := Counts{Total: len(alerts)}
	for _, alert := range alerts {
		switch {
		case alert.Expected:
			counts.Expected++
		case alert.Status == "suppressed":
			counts.Suppressed++
		case alert.Severity == exitcode.SeverityRed:
			counts.Raising.Red++
			raising = append(raising, alert)
		default:
			counts.Raising.Yellow++
			alert.Severity = exitcode.SeverityYellow
			raising = append(raising, alert)
		}
	}
	return counts, raising
}

// less orders two alerts: severity (RED first), starts_at ascending, host,
// name, target. (host, name, target) is unique in a verdict, so the order is
// total.
func less(a, b Alert) bool {
	if a.Severity != b.Severity {
		return a.Severity == exitcode.SeverityRed
	}
	if !a.StartsAt.Equal(b.StartsAt) {
		return a.StartsAt.Before(b.StartsAt)
	}
	if a.Host < b.Host {
		return true
	}
	if a.Host > b.Host {
		return false
	}
	if c := cmp.Compare(a.Name, b.Name); c != 0 {
		return c == -1
	}
	return cmp.Compare(a.Target, b.Target) == -1
}

// sortAlerts puts the raising alerts in the block's order.
func sortAlerts(alerts []Alert) {
	sort.SliceStable(alerts, func(i, j int) bool { return less(alerts[i], alerts[j]) })
}

// blockAlert carries one raising alert. A raising alert is RED or YELLOW, so a
// GREEN one that reached the raising set is published as YELLOW.
func blockAlert(alert Alert) BlockAlert {
	severity := exitcode.SeverityYellow
	if alert.Severity == exitcode.SeverityRed {
		severity = exitcode.SeverityRed
	}
	return BlockAlert{
		Name:     alert.Name,
		Host:     alert.Host,
		Target:   alert.Target,
		Severity: severity,
		StartsAt: stamp(alert.StartsAt),
		RuleID:   alert.RuleID,
		Replicas: nonNil(alert.Replicas),
		Reasons:  nonNil(alert.Reasons),
	}
}

// stamp is the summary's own timestamp form: RFC 3339 in UTC, the fraction kept
// only when there is one.
func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func stampPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	value := stamp(*t)
	return &value
}

// nonNil writes an empty list, never null.
func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

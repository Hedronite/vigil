package ui

import "strconv"

// body is a panel's rows, or the one that says why it has none.
func (p panel) body() []line {
	if len(p.rows) == 0 {
		return []line{text(p.empty)}
	}
	return p.rows
}

// heading is the title with its count, and how much of the list is on screen.
func (p panel) heading(mark string, shown int) line {
	said := mark + p.title
	if n := len(p.rows); n > 0 {
		said += " (" + strconv.Itoa(n) + ")"
		if shown < n {
			said += "  showing " + strconv.Itoa(shown) + " of " + strconv.Itoa(n)
		}
	}
	if p.note != "" {
		said += "  [" + p.note + "]"
	}
	return text(said)
}

func (p panel) draw(mark string, shown int) []line {
	out := []line{p.heading(mark, shown)}
	for _, row := range p.body()[:shown] {
		out = append(out, join(text("    "), row))
	}
	return out
}

// every is each panel in full, with a blank line before each.
func every(list []panel) []line {
	var out []line
	for _, p := range list {
		out = append(append(out, text("")), p.draw("", len(p.body()))...)
	}
	return out
}

// allot shares room, in lines, between panels that each take a title and at
// least one row. The focused panel is served first, the others a row at a
// time in turn.
func allot(need []int, focus, room int) []int {
	shown := make([]int, len(need))
	for i := range shown {
		shown[i] = 1
	}
	spare := room - 2*len(need)
	first := max(0, min(spare, need[focus]-1))
	shown[focus] += first
	spare -= first
	for grew := true; grew; {
		grew = false
		for i := range shown {
			if spare > 0 && shown[i] < need[i] {
				shown[i]++
				spare--
				grew = true
			}
		}
	}
	return shown
}

// fitted draws the panels into exactly room lines, with a blank line between
// panels when everything fits that way.
func fitted(list []panel, focus, room int) []line {
	focus %= len(list)
	need, all := make([]int, len(list)), 0
	for i, p := range list {
		need[i] = len(p.body())
		all += need[i] + 2
	}
	airy := all <= room
	shown := allot(need, focus, room)
	var out []line
	for i, p := range list {
		mark := "  "
		if i == focus {
			mark = "> "
		}
		if airy {
			out = append(out, text(""))
		}
		out = append(out, p.draw(mark, shown[i])...)
	}
	for len(out) < room {
		out = append(out, text(""))
	}
	return out
}

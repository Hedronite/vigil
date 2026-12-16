package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Hedronite/vigil/internal/exitcode"
)

const plantedToken = "planted.token.value.padded.past.32.bytes"

// floored pads a fixture secret past the 32 byte floor. The padding is joined
// on here so that no scanner takes a fixture for a real secret.
func floored(secret string) string { return secret + " padded past the 32 byte floor" }

// serveTokenFiles writes one good token file per class and returns their paths.
func serveTokenFiles(t *testing.T) map[string]string {
	t.Helper()
	dir := t.TempDir()
	paths := map[string]string{}
	for _, class := range []string{"read", "signal", "testimony", "cubit", "vantage"} {
		paths[class] = filepath.Join(dir, class+".token")
		if err := os.WriteFile(paths[class], []byte(plantedToken+"-"+class), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

func serveWithTokens(t *testing.T, paths map[string]string) (int, string) {
	t.Helper()
	publish(t, vendoredDoc(t, "green"), generated)
	t.Setenv("VIGIL_READ_TOKEN_FILE", paths["read"])
	t.Setenv("VIGIL_SIGNAL_TOKEN_FILE", paths["signal"])
	t.Setenv("VIGIL_TESTIMONY_TOKEN_FILE", paths["testimony"])
	t.Setenv("VIGIL_TEST_CUBIT_TOKEN", paths["cubit"])
	t.Setenv("VIGIL_TEST_VANTAGE_TOKEN", paths["vantage"])
	config := writeText(t, "config.yaml", `apiVersion: vigil.config/v0
listen: "127.0.0.1:10082"
authorities:
  - id: simplex
    via: push
    vantages:
      - slug: lab
        token_file: env:VIGIL_TEST_VANTAGE_TOKEN
  - id: augur
    via: push
sources:
  - id: cubit
    via: push
    hosts:
      - slug: lab
        token_file: env:VIGIL_TEST_CUBIT_TOKEN
tokens:
  read_file: env:VIGIL_READ_TOKEN_FILE
  signal_file: env:VIGIL_SIGNAL_TOKEN_FILE
  testimony_file: env:VIGIL_TESTIMONY_TOKEN_FILE
`)
	code, _, errs := call(t, liveHandlers(), "serve", "--config", config)
	return code, errs
}

// TestServeRefusesASpoiledTokenByPath: every token class is refused at start
// when its file is a symlink or looser than 0600, naming the path and never the
// content.
func TestServeRefusesASpoiledTokenByPath(t *testing.T) {
	spoil := map[string]func(t *testing.T, path string) string{
		"symlink": func(t *testing.T, path string) string {
			link := path + ".link"
			if err := os.Symlink(path, link); err != nil {
				t.Fatal(err)
			}
			return link
		},
		"mode 0644": func(t *testing.T, path string) string {
			if err := os.Chmod(path, 0o644); err != nil {
				t.Fatal(err)
			}
			return path
		},
	}
	for class, wantCode := range map[string]string{
		"read": "token_unusable", "signal": "token_unusable",
		"testimony": "token_unusable", "cubit": "cubit_token_unusable",
		"vantage": "vantage_token_unusable",
	} {
		for kind, spoiled := range spoil {
			t.Run(class+" "+kind, func(t *testing.T) {
				paths := serveTokenFiles(t)
				paths[class] = spoiled(t, paths[class])
				code, errs := serveWithTokens(t, paths)
				if code != exitcode.Startup || !strings.Contains(errs, `"`+wantCode+`"`) {
					t.Fatalf("exit=%d stderr=%q, want %d and %s", code, errs, exitcode.Startup, wantCode)
				}
				if !strings.Contains(errs, paths[class]) || strings.Contains(errs, plantedToken) {
					t.Fatalf("stderr %q must name %s and never the content", errs, paths[class])
				}
			})
		}
	}
}

// TestATokenWrittenWhereItsPathBelongsIsNotEchoed: an environment override that
// names no file may be the token itself, so it is not printed.
func TestATokenWrittenWhereItsPathBelongsIsNotEchoed(t *testing.T) {
	for _, class := range []string{"read", "signal", "testimony"} {
		paths := serveTokenFiles(t)
		paths[class] = plantedToken
		code, errs := serveWithTokens(t, paths)
		if code != exitcode.Startup || strings.Contains(errs, plantedToken) {
			t.Errorf("%s: exit=%d stderr=%q", class, code, errs)
		}
	}
}

// TestACubitSlugIsNotAFormatString: the shared-token refusal prints the slug as
// written.
func TestACubitSlugIsNotAFormatString(t *testing.T) {
	var zero [32]byte
	one := [32]byte{1}
	err := distinctCubitTokens(one, zero, zero, map[string][32]byte{"a%sb": one})
	ee, ok := exitcode.As(err)
	if !ok || ee.Message != "the Cubit token for host a%sb must differ from the read token" {
		t.Fatalf("%+v", ee)
	}
}

// TestAVantageSlugIsNotAFormatString: the shared-token refusal prints the
// vantage slug as written.
func TestAVantageSlugIsNotAFormatString(t *testing.T) {
	var zero [32]byte
	one := [32]byte{1}
	err := distinctVantageTokens(one, zero, zero, nil, map[string][32]byte{"a%sb": one})
	ee, ok := exitcode.As(err)
	if !ok || ee.Message != "the Simplex vantage token for vantage a%sb must differ from the read token" {
		t.Fatalf("%+v", ee)
	}
}

// TestServeRefusesAShortToken: every token class under 32 bytes, however it is
// padded, is refused at start by path and never by content.
func TestServeRefusesAShortToken(t *testing.T) {
	const short = "planted-token-of-31-bytes-aaaaa"
	if len(short) != 31 {
		t.Fatal("the planted token must be one byte short")
	}
	for class, wantCode := range map[string]string{
		"read": "token_unusable", "signal": "token_unusable",
		"testimony": "token_unusable", "cubit": "cubit_token_unusable",
		"vantage": "vantage_token_unusable",
	} {
		t.Run(class, func(t *testing.T) {
			paths := serveTokenFiles(t)
			if err := os.WriteFile(paths[class], []byte("   "+short+"\n\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			code, errs := serveWithTokens(t, paths)
			if code != exitcode.Startup || !strings.Contains(errs, `"`+wantCode+`"`) {
				t.Fatalf("exit=%d stderr=%q, want %d and %s", code, errs, exitcode.Startup, wantCode)
			}
			if !strings.Contains(errs, paths[class]) || !strings.Contains(errs, "32 bytes") || strings.Contains(errs, short) {
				t.Fatalf("stderr %q must name %s and the length, never the content", errs, paths[class])
			}
		})
	}
}

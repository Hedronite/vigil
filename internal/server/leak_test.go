package server

import (
	"io"
	"log"
	"os"
	"runtime/pprof"
	"testing"
)

// TestMain verifies that the server package's background goroutines all exit
// with their tests, using the standard library's goroutineleak profile.
func TestMain(m *testing.M) {
	code := m.Run()
	prof := pprof.Lookup("goroutineleak")
	if prof == nil {
		log.Print("goroutineleak profile is unavailable")
		os.Exit(2)
	}
	if err := prof.WriteTo(io.Discard, 0); err != nil {
		log.Printf("goroutineleak profile: %v", err)
		os.Exit(2)
	}
	if n := prof.Count(); n > 0 {
		log.Printf("goroutineleak: %d leaked goroutine(s)", n)
		code = 1
	}
	os.Exit(code)
}

// Package feed is what Oculi knows about a running Vigil: where it is, the
// read token, the last good summary and signal list, and how old they are.
//
// It reads two files and two routes and writes nothing. All HTTP goes through
// internal/httpx. It draws nothing and imports no terminal library; the clock
// is handed in, so a test never waits.
//
// Oculi never shows old data as current. A failed fetch keeps the last good
// answer beside the reason it failed, and an answer older than twice the
// interval is marked stale.
package feed

// Package ui draws what internal/oculi/feed holds and answers the keys.
//
// A frame is a pure function of one snapshot and one screen, so what is on the
// screen at a moment can be written down and compared. Every state has a word
// beside any colour, nothing is cut inside a word, and an answer the feed
// calls stale is never drawn as a current colour.
//
// Only this package and cmd/oculi import the terminal libraries.
package ui

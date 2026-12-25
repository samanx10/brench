//go:build !windows

package main

import (
	"errors"
	"time"
)

var errNoConPTY = errors.New("run and script need a Windows ConPTY; on unix capture with `script` and use analyze")

// runPTY is Windows only. On unix capture with util-linux script and replay:
//
//	script -qfec 'stty cols 80 rows 32; brench run ... --live' cap.typescript
//	ttycheck analyze -cols 80 cap.typescript
func runPTY(cmd []string, cols, rows int, stopAfter, timeout time.Duration) (capture, error) {
	return capture{}, errNoConPTY
}

type ptySession struct{}

func startPTY(cmd []string, cols, rows int) (*ptySession, error) { return nil, errNoConPTY }
func (s *ptySession) send(b []byte)                              {}
func (s *ptySession) output() []byte                             { return nil }
func (s *ptySession) wait(d time.Duration) bool                  { return true }
func (s *ptySession) finish() (capture, error)                   { return capture{}, errNoConPTY }

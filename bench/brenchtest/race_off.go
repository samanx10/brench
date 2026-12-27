//go:build !race

package brenchtest

// RaceEnabled is true when the test binary was built with -race. The race
// detector slows Go code several times over, so a latency limit that holds
// in a normal build may need a looser value under -race.
const RaceEnabled = false

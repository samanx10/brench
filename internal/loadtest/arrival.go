package loadtest

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/samanx10/brench/internal/models"
)

// Arrival processes of a constant-rate run (TestConfig.Arrival).
//
// The schedule maps slot k to a position in "slot space" and then through
// the inverse of the cumulative rate N(t) to a due time (schedule.go):
// uniform puts slot k at k, so slots are evenly spaced at the rate (and
// follow ramps and stages); burst:N puts slots k..k+N-1 of a group at the
// group's first position, so N arrivals share one instant and groups come
// every N/rate seconds; poisson puts slot k at E_k, the k-th arrival of a
// unit-rate Poisson process (exponential gaps), so through N it is a
// Poisson process at the schedule's rate, ramps and stages included (a
// time change of a unit-rate process).
//
// Every slot keeps an absolute due time, and latency counts from it, so the
// coordinated-omission correction is the same for every process.

type arrivalKind uint8

const (
	arrivalUniform arrivalKind = iota
	arrivalBurst
	arrivalPoisson
)

// defaultBurst is the group size of a bare "burst".
const defaultBurst = 10

// maxBurst bounds burst:N.
const maxBurst = 10000

type arrival struct {
	kind  arrivalKind
	burst int64         // arrivalBurst: arrivals per group
	pois  *poissonSlots // arrivalPoisson
}

// ParseArrival checks an arrival spec ("", uniform, poisson, burst,
// burst:N) and returns it in canonical form ("" for uniform, burst:N).
func ParseArrival(spec string) (string, error) {
	kind, n, err := parseArrival(spec)
	if err != nil {
		return "", err
	}
	switch kind {
	case arrivalPoisson:
		return models.ArrivalPoisson, nil
	case arrivalBurst:
		return models.ArrivalBurst + ":" + strconv.FormatInt(n, 10), nil
	}
	return "", nil
}

func parseArrival(spec string) (arrivalKind, int64, error) {
	s := strings.ToLower(strings.TrimSpace(spec))
	switch s {
	case "", models.ArrivalUniform:
		return arrivalUniform, 0, nil
	case models.ArrivalPoisson:
		return arrivalPoisson, 0, nil
	case models.ArrivalBurst:
		return arrivalBurst, defaultBurst, nil
	}
	if rest, ok := strings.CutPrefix(s, models.ArrivalBurst+":"); ok {
		n, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
		if err != nil || n < 1 || n > maxBurst {
			return 0, 0, fmt.Errorf("arrival %q: burst:N wants N from 1 to %d arrivals at once (burst:20)", spec, maxBurst)
		}
		if n == 1 {
			return arrivalUniform, 0, nil
		}
		return arrivalBurst, n, nil
	}
	return 0, 0, fmt.Errorf("arrival %q: use uniform (evenly spaced), poisson (random gaps at the same average rate) or burst:N (N at once)", spec)
}

// newArrival builds the arrival of a validated spec. seed seeds a poisson
// process.
func newArrival(spec string, seed uint64) arrival {
	kind, n, err := parseArrival(spec)
	if err != nil {
		return arrival{}
	}
	a := arrival{kind: kind, burst: n}
	if kind == arrivalPoisson {
		a.pois = newPoissonSlots(seed)
	}
	return a
}

// pos is slot k's position in slot space (k >= 0).
func (a arrival) pos(k int64) float64 {
	switch a.kind {
	case arrivalBurst:
		return float64(k / a.burst * a.burst)
	case arrivalPoisson:
		return a.pois.pos(k)
	}
	return float64(k)
}

// countBelow is how many slots have a position below x: pos(k) < x
// exactly for k < countBelow(x) (positions never decrease).
func (a arrival) countBelow(x float64) int64 {
	if !(x > 0) {
		return 0
	}
	switch a.kind {
	case arrivalBurst:
		return int64(math.Ceil(x/float64(a.burst))) * a.burst
	case arrivalPoisson:
		return a.pois.countBelow(x)
	}
	return int64(math.Ceil(x))
}

// poissonSlots holds the arrival times E_k of a unit-rate Poisson process:
// E_0 = 0 and E_k = g_0 + ... + g_(k-1), each gap g_j an exponential drawn
// from a counter-based generator (seed, j). Any slot's position can be
// rebuilt from the position of its block's first slot (marks), so a run
// never stores every arrival: blocks of 1024 positions are built on demand
// into a small cache that senders read without a lock (slots are claimed
// in order, so they hit the same block); marks grow as the run goes.
type poissonSlots struct {
	seed  uint64
	mu    sync.Mutex
	marks []float64 // marks[b] = E_(b*poisBlock); guarded by mu
	cache [poisCache]atomic.Pointer[poisBlockVals]
}

const (
	poisBlock = 1024
	poisCache = 64
)

type poisBlockVals struct {
	b int64
	v [poisBlock]float64
}

func newPoissonSlots(seed uint64) *poissonSlots {
	return &poissonSlots{seed: seed, marks: []float64{0}}
}

// gap is the exponential gap after slot j: -ln(u), u uniform in (0, 1].
func (p *poissonSlots) gap(j int64) float64 {
	x := splitmix64(p.seed ^ uint64(j)*0x9e3779b97f4a7c15)
	u := float64(x>>11+1) / (1 << 53)
	return -math.Log(u)
}

func splitmix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ x>>30) * 0xbf58476d1ce4e5b9
	x = (x ^ x>>27) * 0x94d049bb133111eb
	return x ^ x>>31
}

// mark returns marks[b], extending marks as needed.
func (p *poissonSlots) mark(b int64) float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.markLocked(b)
}

func (p *poissonSlots) markLocked(b int64) float64 {
	for int64(len(p.marks)) <= b {
		last := int64(len(p.marks) - 1)
		e := p.marks[last]
		for j := last * poisBlock; j < (last+1)*poisBlock; j++ {
			e += p.gap(j)
		}
		p.marks = append(p.marks, e)
	}
	return p.marks[b]
}

// block returns the positions of block b's slots.
func (p *poissonSlots) block(b int64) *poisBlockVals {
	c := &p.cache[b%poisCache]
	if v := c.Load(); v != nil && v.b == b {
		return v
	}
	v := &poisBlockVals{b: b}
	e := p.mark(b)
	for i := range v.v {
		v.v[i] = e
		e += p.gap(b*poisBlock + int64(i))
	}
	p.mu.Lock()
	if int64(len(p.marks)) == b+1 {
		p.marks = append(p.marks, e) // the next block's mark, for free
	}
	p.mu.Unlock()
	c.Store(v)
	return v
}

func (p *poissonSlots) pos(k int64) float64 {
	if k <= 0 {
		return 0
	}
	return p.block(k / poisBlock).v[k%poisBlock]
}

func (p *poissonSlots) countBelow(x float64) int64 {
	// The block whose first slot is the last one below x.
	p.mu.Lock()
	for p.marks[len(p.marks)-1] < x {
		p.markLocked(int64(len(p.marks)))
	}
	b := int64(len(p.marks)-1) - 1
	for b > 0 && p.marks[b] >= x {
		b--
	}
	p.mu.Unlock()
	v := p.block(b)
	i := 0
	for i < poisBlock && v.v[i] < x {
		i++
	}
	return b*poisBlock + int64(i)
}

// arrivalSeed is the seed of a poisson process: the config's, else one
// derived from the run's --seed, else random. Never 0 (0 means "not set").
func arrivalSeed(cfgSeed uint64, seeded bool, seed uint64) uint64 {
	switch {
	case cfgSeed != 0:
		return cfgSeed
	case seeded:
		if s := splitmix64(seed ^ 0x61727269766c6573); s != 0 { // "arrivles"
			return s
		}
		return 1
	}
	for {
		if s := rand.Uint64(); s != 0 {
			return s
		}
	}
}

// ArrivalSeed is arrivalSeed for the CLI, which records the seed a poisson
// run uses in its config before the run starts.
func ArrivalSeed(cfgSeed uint64, seeded bool, seed uint64) uint64 {
	return arrivalSeed(cfgSeed, seeded, seed)
}

// AgentArrivalSeed is agent i's seed for a poisson run whose agents each
// run their own part of the rate: distinct per agent, fixed by base.
func AgentArrivalSeed(base uint64, i int) uint64 {
	if s := splitmix64(base + uint64(i) + 1); s != 0 {
		return s
	}
	return 1
}

// IsPoisson reports whether an arrival spec is a poisson process.
func IsPoisson(spec string) bool {
	k, _, err := parseArrival(spec)
	return err == nil && k == arrivalPoisson
}

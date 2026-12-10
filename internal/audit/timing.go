package audit

import (
	"fmt"
	"os"
	"sort"
	"sync"
	"time"
)

// Stage timing is opt-in (LOUPE_TIMING=1) and only prints a table to stderr at the end of a run.
var stageTimes = struct {
	sync.Mutex
	total map[string]time.Duration
	count map[string]int
}{total: map[string]time.Duration{}, count: map[string]int{}}

var timingOn = os.Getenv("LOUPE_TIMING") == "1"

// stage starts timing a stage; call the returned func when it ends. Free when timing is off.
func stage(name string) func() {
	if !timingOn {
		return func() {}
	}
	t := time.Now()
	return func() {
		d := time.Since(t)
		stageTimes.Lock()
		stageTimes.total[name] += d
		stageTimes.count[name]++
		stageTimes.Unlock()
	}
}

func printStageTimes() {
	if !timingOn {
		return
	}
	stageTimes.Lock()
	defer stageTimes.Unlock()
	names := make([]string, 0, len(stageTimes.total))
	for n := range stageTimes.total {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return stageTimes.total[names[i]] > stageTimes.total[names[j]] })
	fmt.Fprintln(os.Stderr, "loupe timing (browser-seconds, summed over workers):")
	for _, n := range names {
		c := stageTimes.count[n]
		t := stageTimes.total[n]
		fmt.Fprintf(os.Stderr, "  %-28s %8.1f s  x%-5d avg %6.0f ms\n", n, t.Seconds(), c, float64(t.Milliseconds())/float64(c))
	}
}

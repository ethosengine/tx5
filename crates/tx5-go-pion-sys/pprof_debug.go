package main

// Optional Go-runtime introspection for the alpha conductor off-heap leak hunt
// (added 2026-06-18). The conductor's only Go/CGo is this tx5-go-pion-sys archive
// wrapping pion; live telemetry shows the leak is Go LIVE-HEAP resident growth
// (anon climbs to OOM at flat mapping-count / flat-largest-mapping / flat-thread-
// count), so the decisive next signal is the Go runtime's own view.
//
// BOTH knobs are OFF unless their env var is set — a normal build/run is
// byte-for-byte unaffected, and net/http/pprof + runtime are stdlib so go.mod /
// vendor are untouched.
//
//	TX5_GO_PPROF_ADDR   e.g. "127.0.0.1:6060" -> serves net/http/pprof. Capture a
//	                    live Go heap profile (the allocation SITE) with:
//	                        go tool pprof http://127.0.0.1:6060/debug/pprof/heap
//	                    Take two samples an hour apart and diff (-base) — the
//	                    inuse_space growth names the leaking call stack directly.
//	                    Bind localhost only; reach it via `kubectl port-forward`.
//
//	TX5_GO_MEMSTATS_SECS  e.g. "30" -> every N seconds writes one runtime.MemStats
//	                    line to STDERR (captured by the pod log -> Loki, no scrape
//	                    infra needed). This is the live-leak-vs-non-return verdict:
//	                      HeapInuse climbing            => TRUE live-heap leak
//	                      HeapInuse flat, HeapIdle/
//	                        HeapReleased climbing       => Go runtime non-return
//	                                                       (a GODEBUG/GOGC fix, not
//	                                                        a code fix)
//	                    live_objs (Mallocs-Frees) climbing corroborates a true leak.

import (
	"fmt"
	"net/http"
	_ "net/http/pprof"
	"os"
	"runtime"
	"time"
)

func init() {
	if addr := os.Getenv("TX5_GO_PPROF_ADDR"); addr != "" {
		go func() {
			fmt.Fprintf(os.Stderr, "tx5-go-pion: pprof listening on %s (GET /debug/pprof/heap)\n", addr)
			if err := http.ListenAndServe(addr, nil); err != nil {
				fmt.Fprintf(os.Stderr, "tx5-go-pion: pprof server exited: %v\n", err)
			}
		}()
	}

	if v := os.Getenv("TX5_GO_MEMSTATS_SECS"); v != "" {
		var secs int
		if _, err := fmt.Sscanf(v, "%d", &secs); err == nil && secs > 0 {
			go memStatsLoop(time.Duration(secs) * time.Second)
		}
	}
}

// memStatsLoop emits a periodic runtime.MemStats summary to stderr. Kept cheap:
// ReadMemStats stops the world briefly, so the smallest sane interval is a few
// seconds; 30s is plenty to read a multi-GB/hour slope.
func memStatsLoop(interval time.Duration) {
	var m runtime.MemStats
	for {
		runtime.ReadMemStats(&m)
		// HeapInuse  : bytes in in-use spans (the leak, if it climbs).
		// HeapIdle   : bytes in idle (unused) spans; idle-released = returnable-to-OS.
		// HeapReleased: bytes returned to the OS.
		// HeapSys    : bytes of heap address space obtained from the OS.
		// live_objs  : Mallocs-Frees, the count of live heap objects.
		fmt.Fprintf(os.Stderr,
			"tx5-go-pion memstats: heap_inuse=%d heap_idle=%d heap_released=%d heap_sys=%d heap_alloc=%d heap_objects=%d stack_inuse=%d sys=%d next_gc=%d num_gc=%d goroutines=%d live_objs=%d\n",
			m.HeapInuse, m.HeapIdle, m.HeapReleased, m.HeapSys, m.HeapAlloc, m.HeapObjects,
			m.StackInuse, m.Sys, m.NextGC, m.NumGC, runtime.NumGoroutine(), m.Mallocs-m.Frees,
		)
		time.Sleep(interval)
	}
}

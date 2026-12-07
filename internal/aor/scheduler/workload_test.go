package scheduler

import (
	"context"
	"strconv"
	"testing"
)

func BenchmarkWaitWake(b *testing.B) {
	for _, n := range []int{100, 1000, MaxTasks} {
		b.Run(strconv.Itoa(n), func(b *testing.B) {
			b.ReportAllocs()
			ctx := context.Background()
			for b.Loop() {
				done := 0
				err := Demonstrate(ctx, n, func(tr Transition) error {
					if tr.State == Completed {
						done++
					}
					return nil
				})
				if err != nil || done != n {
					b.Fatalf("completed=%d want=%d err=%v", done, n, err)
				}
			}
		})
	}
}

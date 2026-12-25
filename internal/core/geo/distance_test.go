package geo

import (
	"math"
	"testing"
)

func TestLocalDistance(t *testing.T) {
	if Distance(40, 2, 40, 2) != 0 {
		t.Fatal("identical points")
	}
	for _, c := range []struct{ a, b, c, d, want float64 }{
		{0, 0, 0, 0.01, 1111.9492664455875},
		{60, 0, 60, 0.01, 555.9746332227938},
		{-30, 2, -30.01, 2, 1111.9492664455875},
	} {
		got := Distance(c.a, c.b, c.c, c.d)
		if math.Abs(got-c.want) > 1e-8 || got != Distance(c.c, c.d, c.a, c.b) {
			t.Fatal(c, got)
		}
	}
}

package lang

import (
	"math"
	"strconv"
)

// pow10 is JavaScript's Math.pow(10, d) as V8 computes it. For an integer d,
// V8's result is the double nearest 10^d except for the
// exponents below, where it is one unit in the last place below or above.
// List them again with:
//
//	node -e 'for (let k = -330; k <= 310; k++) { const v = Math.pow(10, k), e = Number("1e" + k); if (v !== e) console.log(k, v < e ? "below" : "above") }'
//
// Go's math.Pow differs from V8 more often (10^-21, 10^1.5), so @Round with
// such decimals would show it. A non-integer d still uses math.Pow, which can
// differ from V8 in the last place.
func pow10(d float64) float64 {
	if d != math.Trunc(d) || math.IsInf(d, 0) {
		return math.Pow(10, d)
	}
	k := int(math.Max(-400, math.Min(400, d)))
	v, _ := strconv.ParseFloat("1e"+strconv.Itoa(k), 64) // the nearest double, 0 or +Inf out of range
	switch v8Pow10Off[k] {
	case -1:
		v = math.Nextafter(v, 0)
	case 1:
		v = math.Nextafter(v, math.Inf(1))
	}
	return v
}

var v8Pow10Off = func() map[int]int {
	below := []int{-306, -222, -166, -138, -128, -122, -111, -101, -63, -32, -17, -5, -4, 26, 36, 42, 70,
		95, 96, 136, 142, 191, 218, 232, 242, 244, 260, 279, 284, 290, 294}
	above := []int{-307, -303, -278, -268, -246, -207, -163, -148, -145, -106, -104, -88, -76, -57, -39,
		-29, -24, -23, -21, -20, 29, 34, 39, 49, 58, 61, 111, 126, 165, 166, 169, 187, 210, 215, 225, 273,
		274, 275}
	m := map[int]int{}
	for _, k := range below {
		m[k] = -1
	}
	for _, k := range above {
		m[k] = 1
	}
	return m
}()

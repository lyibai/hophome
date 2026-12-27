package platform

import "math"

// Nearest 形状最像、大小最接近的分辨率
func Nearest(ms [][2]int, w, h int) (r [2]int) {
	best := math.Inf(1)
	for _, m := range ms {
		s := 3*math.Abs(math.Log(float64(m[0]*h)/float64(m[1]*w))) + math.Abs(math.Log(float64(m[0])/float64(w)))
		if s < best {
			best, r = s, m
		}
	}
	return
}

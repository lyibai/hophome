package desk

import "testing"

// 剪贴板里的图片可以来自任何程序
func FuzzDIB(f *testing.F) {
	d := make([]byte, 40+4)
	d[0], d[4], d[8], d[14] = 40, 1, 1, 32
	f.Add(d)
	f.Add(dibToPNG(d))
	f.Fuzz(func(t *testing.T, b []byte) {
		dibToPNG(b)
		pngToDIB(b)
	})
}

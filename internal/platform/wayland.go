package platform

import "unsafe"

// Wayland 有两条路（授权窗口、直接的接口），画面和键鼠各用同一组方法

type wlFrames interface {
	next(ms int) (int, unsafe.Pointer, int)
	cursor() Cursor
	close()
}

type wlInput interface {
	move(x, y int)
	button(b int, down bool)
	wheel(dx, dy int)
	key(code int, down bool)
	text(t string)
}

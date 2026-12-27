//go:build !cgo || !(linux || windows || darwin)

// 不带图形部分的版本：可以当中继，也可以给自己的设备中转，但没有远程桌面
package platform

import (
	"errors"
	"unsafe"
)

type Display struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}
type Capture struct {
	X, Y, W, H int
	Kind       string
}
type Cursor struct {
	X, Y, HX, HY, W, H int
	Visible            bool
	ID                 uint64
	RGBA               []byte
}

func Displays() []Display { return nil }
func OpenCapture(int) (*Capture, error) {
	return nil, errors.New("这个版本不含远程桌面")
}
func (c *Capture) Next(int) (int, unsafe.Pointer, int) { return -1, nil, 0 }
func (c *Capture) Cursor() Cursor                      { return Cursor{} }
func (c *Capture) Close()                              {}
func Modes(int) [][2]int                               { return nil }
func SetMode(int, int, int) bool                       { return false }
func Privacy(bool) bool                                { return false }
func BlockInput(bool) bool                             { return false }
func Pen(int, int, int, int, int, int)                 {}
func PenClear()                                        {}
func InputSync()                                       {}
func FocusPID() int                                    { return 0 }
func TextFocus() int                                   { return -1 }
func MouseMove(int, int)                               {}
func MouseButton(int, bool)                            {}
func Wheel(int, int)                                   {}
func Text(string)                                      {}
func Key(string, bool) bool                            { return false }

func Fit(int, int, int) bool { return false }

func TouchOpen() bool     { return false }
func Touch([][4]int) bool { return false }
func TouchClose()         {}

func WatchClipboard() (func() bool, func()) { return func() bool { return false }, func() {} }

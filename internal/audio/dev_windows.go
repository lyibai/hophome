package audio

/*
#include "wasapi_windows.h"
*/
import "C"

import (
	"errors"
	"runtime"
	"unsafe"
)

type Source struct{ d *C.or_aud }

// OpenSource 之后的 Read 必须在同一个系统线程里调用
func OpenSource() (*Source, error) {
	runtime.LockOSThread()
	d := C.or_aud_open(1)
	if d == nil {
		return nil, errors.New("没有可用的声音输出设备")
	}
	return &Source{d}, nil
}
func (s *Source) Read(pcm []int16) error {
	switch C.or_aud_read(s.d, (*C.int16_t)(unsafe.Pointer(&pcm[0])), Frame) {
	case 0:
		return nil
	case 1:
		return ErrSwitch
	}
	return errors.New("没有可用的声音输出设备")
}

func (s *Source) Close() { C.or_aud_close(s.d) }

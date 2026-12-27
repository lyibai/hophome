//go:build !cgo || !(linux || windows || darwin)

package audio

import "errors"

const (
	Rate  = 48000
	Frame = 960
)

type Encoder struct{}
type Source struct{}

var errNone = errors.New("这个版本不带声音")
var ErrSwitch = errNone

func NewEncoder(int) (*Encoder, error)   { return nil, errNone }
func (e *Encoder) Bitrate(int)           {}
func (e *Encoder) Encode([]int16) []byte { return nil }
func (e *Encoder) Close()                {}
func OpenSource() (*Source, error)       { return nil, errNone }
func (s *Source) Read([]int16) error     { return errNone }
func (s *Source) Close()                 {}
func Silent([]int16) bool                { return true }

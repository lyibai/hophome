//go:build cgo

package audio

import "github.com/lyibai/hophome/internal/platform"

type Source struct{ s *platform.Sound }

func OpenSource() (*Source, error) {
	s, err := platform.OpenSound()
	if err != nil {
		return nil, err
	}
	return &Source{s}, nil
}

// Read 填满一帧；出错表示需要重开
func (s *Source) Read(pcm []int16) error {
	if !s.s.Read(pcm) {
		return ErrSwitch
	}
	return nil
}
func (s *Source) Close() { s.s.Close() }

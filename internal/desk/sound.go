package desk

import (
	"context"
	"time"

	"github.com/lyibai/hophome/internal/audio"
	"github.com/lyibai/hophome/internal/wire"
)

const soundRate = 96000

// setSound 操作端打开或关掉声音
func (d *desktop) setSound(on bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.mute != nil {
		d.mute()
		d.mute = nil
	}
	if on && !d.opts.NoSound {
		ctx, stop := context.WithCancel(d.ctx)
		d.mute = stop
		go d.soundLoop(ctx)
	}
}

// soundLoop 采集正在播放的声音。线路慢时丢掉来不及发的，不排队，免得声音越来越晚
func (d *desktop) soundLoop(ctx context.Context) {
	e, err := audio.NewEncoder(soundRate)
	if err != nil {
		d.json(map[string]any{"t": "nosound", "m": err.Error()})
		return
	}
	defer e.Close()
	q := make(chan []byte, 5)
	go func() {
		for {
			select {
			case b := <-q:
				if d.send(b) != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()
	told := false
	for pcm := make([]int16, audio.Frame*2); ctx.Err() == nil; {
		s, err := audio.OpenSource()
		quiet := 0
		for err == nil && ctx.Err() == nil {
			if err = s.Read(pcm); err != nil {
				break
			}
			if audio.Silent(pcm) {
				if quiet++; quiet > 25 { // 静了半秒以后就不发了
					continue
				}
			} else {
				quiet = 0
			}
			if b := e.Encode(pcm); b != nil {
				select {
				case q <- append([]byte{wire.Audio, 1}, b...):
				default:
				}
			}
		}
		if s != nil {
			s.Close()
		}
		if err == audio.ErrSwitch {
			continue
		}
		if err != nil && !told {
			told = true
			d.json(map[string]any{"t": "nosound", "m": err.Error()})
		}
		select {
		case <-ctx.Done():
		case <-time.After(3 * time.Second):
		}
	}
}

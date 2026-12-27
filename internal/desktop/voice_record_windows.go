//go:build windows

package desktop

import (
	"fmt"
	"runtime"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winmmDLL                  = windows.NewLazySystemDLL("winmm.dll")
	procWaveInOpen            = winmmDLL.NewProc("waveInOpen")
	procWaveInPrepareHeader   = winmmDLL.NewProc("waveInPrepareHeader")
	procWaveInUnprepareHeader = winmmDLL.NewProc("waveInUnprepareHeader")
	procWaveInAddBuffer       = winmmDLL.NewProc("waveInAddBuffer")
	procWaveInStart           = winmmDLL.NewProc("waveInStart")
	procWaveInStop            = winmmDLL.NewProc("waveInStop")
	procWaveInReset           = winmmDLL.NewProc("waveInReset")
	procWaveInClose           = winmmDLL.NewProc("waveInClose")
)

const (
	waveMapper    = 0xFFFFFFFF
	callbackNull  = 0
	whdrDone      = 0x00000001
	waveFormatPCM = 1
)

type waveFormatEx struct {
	wFormatTag      uint16
	nChannels       uint16
	nSamplesPerSec  uint32
	nAvgBytesPerSec uint32
	nBlockAlign     uint16
	wBitsPerSample  uint16
	cbSize          uint16
}

type waveHdr struct {
	lpData          uintptr
	dwBufferLength  uint32
	dwBytesRecorded uint32
	dwUser          uintptr
	dwFlags         uint32
	dwLoops         uint32
	lpNext          uintptr
	reserved        uintptr
}

// pcmRecorder captures 16 kHz mono 16-bit PCM from the default Windows audio
// input device until closed. Stream delivers 100 ms chunks; the recorder's
// goroutine owns the WinMM buffers and cleans them up on exit.
type pcmRecorder struct {
	handle uintptr
	bufs   [][]byte
	hdrs   []*waveHdr
	closed int32
	done   chan struct{}
}

func startPCMRecorder() (*pcmRecorder, error) {
	r := &pcmRecorder{done: make(chan struct{})}
	var format waveFormatEx
	format.wFormatTag = waveFormatPCM
	format.nChannels = 1
	format.nSamplesPerSec = voiceSampleRate
	format.nAvgBytesPerSec = voiceSampleRate * 2
	format.nBlockAlign = 2
	format.wBitsPerSample = 16

	var handle uintptr
	rv, _, _ := procWaveInOpen.Call(
		uintptr(unsafe.Pointer(&handle)),
		uintptr(waveMapper),
		uintptr(unsafe.Pointer(&format)),
		0, 0, callbackNull,
	)
	if rv != 0 {
		return nil, fmt.Errorf("waveInOpen failed (code %d)", rv)
	}
	r.handle = handle

	const numBuffers = 4
	const bufBytes = voiceSampleRate * 2 * voiceChunkMs / 1000 // 3200 bytes = 100 ms
	r.bufs = make([][]byte, numBuffers)
	r.hdrs = make([]*waveHdr, numBuffers)
	cleanup := func() {
		_, _, _ = procWaveInReset.Call(r.handle)
		for _, h := range r.hdrs {
			if h != nil {
				_, _, _ = procWaveInUnprepareHeader.Call(r.handle, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(waveHdr{}))
			}
		}
		_, _, _ = procWaveInClose.Call(r.handle)
	}
	for i := 0; i < numBuffers; i++ {
		r.bufs[i] = make([]byte, bufBytes)
		h := &waveHdr{lpData: uintptr(unsafe.Pointer(&r.bufs[i][0])), dwBufferLength: bufBytes}
		r.hdrs[i] = h
		if rv, _, _ := procWaveInPrepareHeader.Call(r.handle, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(waveHdr{})); rv != 0 {
			cleanup()
			return nil, fmt.Errorf("waveInPrepareHeader failed (code %d)", rv)
		}
		if rv, _, _ := procWaveInAddBuffer.Call(r.handle, uintptr(unsafe.Pointer(h)), unsafe.Sizeof(waveHdr{})); rv != 0 {
			cleanup()
			return nil, fmt.Errorf("waveInAddBuffer failed (code %d)", rv)
		}
	}
	if rv, _, _ := procWaveInStart.Call(r.handle); rv != 0 {
		cleanup()
		return nil, fmt.Errorf("waveInStart failed (code %d)", rv)
	}
	runtime.KeepAlive(r)
	return r, nil
}

// Stream starts the capture goroutine and returns a channel of PCM chunks.
func (r *pcmRecorder) Stream() <-chan []byte {
	ch := make(chan []byte, 32)
	go r.loop(ch)
	return ch
}

func (r *pcmRecorder) loop(ch chan<- []byte) {
	defer close(r.done)
	defer close(ch)
	hdrSize := unsafe.Sizeof(waveHdr{})
	for atomic.LoadInt32(&r.closed) == 0 {
		sent := false
		for _, h := range r.hdrs {
			flags := atomic.LoadUint32(&h.dwFlags)
			if flags&whdrDone == 0 {
				continue
			}
			n := int(h.dwBytesRecorded)
			if n > 0 && int(h.dwBufferLength) > 0 {
				if n > int(h.dwBufferLength) {
					n = int(h.dwBufferLength)
				}
				idx := 0
				for i, hh := range r.hdrs {
					if hh == h {
						idx = i
						break
					}
				}
				out := make([]byte, n)
				copy(out, r.bufs[idx][:n])
				atomic.StoreUint32(&h.dwFlags, flags&^whdrDone)
				atomic.StoreUint32(&h.dwBytesRecorded, 0)
				_, _, _ = procWaveInAddBuffer.Call(r.handle, uintptr(unsafe.Pointer(h)), hdrSize)
				select {
				case ch <- out:
					sent = true
				default:
				}
			} else {
				atomic.StoreUint32(&h.dwFlags, flags&^whdrDone)
				atomic.StoreUint32(&h.dwBytesRecorded, 0)
				_, _, _ = procWaveInAddBuffer.Call(r.handle, uintptr(unsafe.Pointer(h)), hdrSize)
			}
		}
		if !sent {
			time.Sleep(8 * time.Millisecond)
		}
	}
	// Reclaim all buffers before releasing the device.
	_, _, _ = procWaveInStop.Call(r.handle)
	_, _, _ = procWaveInReset.Call(r.handle)
	for _, h := range r.hdrs {
		_, _, _ = procWaveInUnprepareHeader.Call(r.handle, uintptr(unsafe.Pointer(h)), hdrSize)
	}
	_, _, _ = procWaveInClose.Call(r.handle)
	runtime.KeepAlive(r)
}

// Close stops recording and releases the audio device.
func (r *pcmRecorder) Close() {
	if r == nil {
		return
	}
	atomic.StoreInt32(&r.closed, 1)
	<-r.done
}

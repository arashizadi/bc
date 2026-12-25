package monitor

import (
	"bufio"
	"bytes"
	"context"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// GPUStream keeps one nvidia-smi running in loop mode and remembers its latest reading.
// Starting nvidia-smi is expensive (it initializes the driver each time), so the monitor
// reads this stream instead of launching the tool for every sample.
type GPUStream struct {
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	latest []GPUStat
	err    error
}

// StartGPUStream runs tool with the GPU query every interval until Stop.
func StartGPUStream(tool string, interval time.Duration) (*GPUStream, error) {
	ctx, cancel := context.WithCancel(context.Background())
	args := append([]string{"--query-gpu=index," + gpuQuery[0][len("--query-gpu="):], gpuQuery[1]},
		"--loop-ms="+strconv.Itoa(int(interval.Milliseconds())))
	cmd := exec.CommandContext(ctx, tool, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	s := &GPUStream{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		sc := bufio.NewScanner(out)
		var batch, prev []GPUStat
		for sc.Scan() {
			line := sc.Bytes()
			comma := bytes.IndexByte(line, ',')
			if comma < 0 {
				continue
			}
			// Each loop prints one line per GPU, starting again at index 0.
			if string(bytes.TrimSpace(line[:comma])) == "0" && len(batch) > 0 {
				prev, batch = batch, nil
			}
			batch = append(batch, parseGPU(line[comma+1:])...)
			// Publish as lines arrive; GPUs not yet re-read keep their previous values.
			cur := append([]GPUStat(nil), batch...)
			if len(prev) > len(cur) {
				cur = append(cur, prev[len(cur):]...)
			}
			s.publish(cur)
		}
		err := cmd.Wait()
		s.mu.Lock()
		s.err = err
		s.latest = nil // an old reading must not look like a current one
		s.mu.Unlock()
	}()
	return s, nil
}

func (s *GPUStream) publish(batch []GPUStat) {
	s.mu.Lock()
	s.latest = append(s.latest[:0:0], batch...)
	s.mu.Unlock()
}

// Latest returns the most recent reading (nil before the first one).
func (s *GPUStream) Latest() []GPUStat {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]GPUStat(nil), s.latest...)
}

// Stop ends nvidia-smi and waits for the reader to finish.
func (s *GPUStream) Stop() {
	if s == nil {
		return
	}
	s.cancel()
	<-s.done
}

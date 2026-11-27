package monitor

import "testing"

func FuzzParseGPU(f *testing.F) {
	f.Add([]byte("0, NVIDIA RTX 4090, 45, 2048, 24564, 61, 120.5\n"))
	f.Add([]byte("garbage\n,,,\n1, x, [N/A], [N/A], 0, , \n"))
	f.Fuzz(func(t *testing.T, out []byte) {
		_ = parseGPU(out) // nvidia-smi output varies by driver; parsing must never panic
	})
}

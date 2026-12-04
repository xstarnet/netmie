//go:build !darwin

package tun

func newInboundTun(config *Config, _ int) (Tun, error) {
	return NewTun(config)
}

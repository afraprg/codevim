//go:build windows

package termpanel

// Start reports that the integrated terminal is unavailable on Windows.
func Start(shell, dir string, cols, rows int, onUpdate, onExit func()) (*Terminal, error) {
	return nil, ErrUnsupported
}

// Resize is a no-op on Windows.
func (t *Terminal) Resize(cols, rows int) {}

// Close is a no-op on Windows.
func (t *Terminal) Close() {}

func (t *Terminal) kill() {}

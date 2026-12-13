package cli

var terminalKeys = map[string]string{
	"enter": "\r", "ctrl-c": "\x03", "ctrl-d": "\x04", "ctrl-z": "\x1a",
	"esc": "\x1b", "tab": "\t", "up": "\x1b[A", "down": "\x1b[B",
	"right": "\x1b[C", "left": "\x1b[D", "backspace": "\x7f",
}

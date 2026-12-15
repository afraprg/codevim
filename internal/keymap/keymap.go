package keymap

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Global is the context name for bindings that apply everywhere.
const Global = ""

// Explorer is the context active while the file explorer has focus.
const Explorer = "explorer"

// Binding maps a key sequence to a command in a context.
type Binding struct {
	Seq     Sequence
	Command string
	Context string
	User    bool
}

// Conflict describes bindings that cannot all work.
type Conflict struct {
	Keys     string
	Context  string
	Commands []string
	Reason   string
}

// Keymap resolves key sequences to commands.
type Keymap struct {
	bindings  []Binding
	exact     map[string]map[string]string // context → sequence → command
	prefixes  map[string]map[string]bool   // context → proper prefixes
	Conflicts []Conflict
}

// UserBindings is ctx → command → list of key sequences.
type UserBindings map[string]map[string][]string

// New builds a keymap from defaults plus user overrides. A user entry
// replaces all default keys of that command in that context; keys taken from
// other commands' defaults move to the user's command.
func New(defaults []Binding, user UserBindings) (*Keymap, []error) {
	var errs []error
	var all []Binding
	overridden := map[string]bool{} // ctx + "\x00" + cmd
	userKeys := map[string]bool{}   // ctx + "\x00" + seq
	var userBindings []Binding
	ctxs := make([]string, 0, len(user))
	for ctx := range user {
		ctxs = append(ctxs, ctx)
	}
	sort.Strings(ctxs)
	for _, ctx := range ctxs {
		cmds := make([]string, 0, len(user[ctx]))
		for cmd := range user[ctx] {
			cmds = append(cmds, cmd)
		}
		sort.Strings(cmds)
		for _, cmd := range cmds {
			overridden[ctx+"\x00"+cmd] = true
			for _, ks := range user[ctx][cmd] {
				seq, err := ParseSequence(ks)
				if err != nil {
					errs = append(errs, fmt.Errorf("keybindings: %s: %w", cmd, err))
					continue
				}
				userKeys[ctx+"\x00"+seq.String()] = true
				userBindings = append(userBindings, Binding{Seq: seq, Command: cmd, Context: ctx, User: true})
			}
		}
	}
	for _, b := range defaults {
		if overridden[b.Context+"\x00"+b.Command] || userKeys[b.Context+"\x00"+b.Seq.String()] {
			continue
		}
		all = append(all, b)
	}
	all = append(all, userBindings...)
	k := &Keymap{exact: map[string]map[string]string{}, prefixes: map[string]map[string]bool{}}
	for _, b := range all {
		key := b.Seq.String()
		ex := k.exact[b.Context]
		if ex == nil {
			ex = map[string]string{}
			k.exact[b.Context] = ex
		}
		if prev, ok := ex[key]; ok {
			if prev != b.Command {
				k.Conflicts = append(k.Conflicts, Conflict{Keys: key, Context: b.Context, Commands: []string{prev, b.Command}, Reason: "same keys bound twice; first wins"})
			}
			continue
		}
		ex[key] = b.Command
		k.bindings = append(k.bindings, b)
		px := k.prefixes[b.Context]
		if px == nil {
			px = map[string]bool{}
			k.prefixes[b.Context] = px
		}
		for i := 1; i < len(b.Seq); i++ {
			px[b.Seq[:i].String()] = true
		}
	}
	// A complete binding that is also the start of a longer one makes the
	// longer one unreachable.
	for ctx, px := range k.prefixes {
		for p := range px {
			if cmd, ok := k.exact[ctx][p]; ok {
				var longer []string
				for _, b := range k.bindings {
					if b.Context == ctx && len(b.Seq) > 1 && strings.HasPrefix(b.Seq.String(), p+" ") {
						longer = append(longer, b.Command)
					}
				}
				k.Conflicts = append(k.Conflicts, Conflict{Keys: p, Context: ctx, Commands: append([]string{cmd}, longer...), Reason: "key is both a binding and a sequence prefix; sequences are unreachable"})
			}
		}
	}
	sort.Slice(k.Conflicts, func(i, j int) bool { return k.Conflicts[i].Keys < k.Conflicts[j].Keys })
	return k, errs
}

// Lookup resolves a sequence in a context (falling back to global bindings).
// prefix is true when seq is the start of a longer binding.
func (k *Keymap) Lookup(ctx string, seq Sequence) (cmd string, prefix bool) {
	key := seq.String()
	if ctx != Global {
		if c, ok := k.exact[ctx][key]; ok {
			return c, false
		}
		if k.prefixes[ctx][key] {
			return "", true
		}
	}
	if c, ok := k.exact[Global][key]; ok {
		return c, false
	}
	return "", k.prefixes[Global][key]
}

// KeysFor returns the sequences bound to cmd in ctx (global when ctx is "").
func (k *Keymap) KeysFor(ctx, cmd string) []Sequence {
	var out []Sequence
	for _, b := range k.bindings {
		if b.Command == cmd && b.Context == ctx {
			out = append(out, b.Seq)
		}
	}
	return out
}

// Bindings returns every active binding.
func (k *Keymap) Bindings() []Binding { return append([]Binding(nil), k.bindings...) }

// IsConflicted reports whether seq in ctx appears in a conflict.
func (k *Keymap) IsConflicted(ctx, seq string) bool {
	for _, c := range k.Conflicts {
		if c.Context == ctx && c.Keys == seq {
			return true
		}
	}
	return false
}

// LoadUserFile reads keybindings.toml. A missing file is not an error.
// Top-level keys are global bindings; tables are contexts:
//
//	"edit.redo" = ["ctrl+shift+z", "ctrl+y"]
//	[explorer]
//	"explorer.newFile" = ["n"]
func LoadUserFile(path string) (UserBindings, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParseUser(string(data))
}

// ParseUser parses the keybindings.toml format.
func ParseUser(data string) (UserBindings, error) {
	var raw map[string]any
	if _, err := toml.Decode(data, &raw); err != nil {
		return nil, err
	}
	out := UserBindings{}
	add := func(ctx, cmd string, v any) error {
		var keys []string
		switch t := v.(type) {
		case string:
			keys = []string{t}
		case []any:
			for _, e := range t {
				s, ok := e.(string)
				if !ok {
					return fmt.Errorf("%s: keys must be strings", cmd)
				}
				keys = append(keys, s)
			}
		default:
			return fmt.Errorf("%s: expected a string or a list of strings", cmd)
		}
		if out[ctx] == nil {
			out[ctx] = map[string][]string{}
		}
		out[ctx][cmd] = keys
		return nil
	}
	for k, v := range raw {
		if tbl, ok := v.(map[string]any); ok {
			for cmd, keys := range tbl {
				if err := add(k, cmd, keys); err != nil {
					return nil, err
				}
			}
			continue
		}
		if err := add(Global, k, v); err != nil {
			return nil, err
		}
	}
	return out, nil
}

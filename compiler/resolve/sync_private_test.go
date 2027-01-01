package resolve

import (
	"strings"
	"testing"
)

// syncPublic is the API of the std/sync types that have internal methods.
// A new method must be added here or to syncInternals (and its self-hosted
// copy), so a helper cannot become callable by being forgotten.
var syncPublic = map[string]string{
	"RwLock":  "new read write release",
	"Channel": "new send try_send recv try_recv recv_ns close is_closed len capacity release",
}

func TestSyncMethodVisibility(t *testing.T) {
	p := resolveSrc(t, "module m\nimport \"std/sync\"\n")
	if len(p.Diags) != 0 {
		t.Fatal(codes(p))
	}
	mod := p.Main.Imports["sync"]
	for owner, names := range syncPublic {
		public := map[string]bool{}
		for _, name := range strings.Fields(names) {
			public[name] = true
		}
		td := mod.Types[owner]
		for name := range td.Methods {
			if public[name] == syncInternals[owner][name] {
				t.Errorf("sync.%s.%s must be listed as either public or internal", owner, name)
			}
			if MethodPrivate(td, name, p.Main) == public[name] {
				t.Errorf("sync.%s.%s: wrong visibility from a user module", owner, name)
			}
			if MethodPrivate(td, name, mod) {
				t.Errorf("sync.%s.%s is hidden from its own module", owner, name)
			}
		}
		for name := range syncInternals[owner] {
			if td.Methods[name] == nil {
				t.Errorf("sync.%s has no internal method %s", owner, name)
			}
		}
	}
}

func TestSyncInternalCalls(t *testing.T) {
	const head = "module m\nimport \"std/sync\"\n"
	for _, tc := range []struct{ name, src, want string }{
		{"put", "func f(c: view[sync.Channel[u64]]) { c.put(1u64) }", "NAME_PRIVATE"},
		{"pop", "func f(c: view[sync.Channel[u64]]) -> u64 { return c.pop() }", "NAME_PRIVATE"},
		{"generic pop", "func f[T](c: view[sync.Channel[T]]) -> T { return c.pop() }", "NAME_PRIVATE"},
		{"read_unlock", "func f(l: view[sync.RwLock[u64]]) { l.read_unlock() }", "NAME_PRIVATE"},
		{"write_unlock", "func f(l: view[sync.RwLock[u64]]) { l.write_unlock() }", "NAME_PRIVATE"},
		{"in unsafe", "func f(l: view[sync.RwLock[u64]]) { unsafe { l.write_unlock() } }", "NAME_PRIVATE"},
		{"same name in a user type", "struct Channel { n: u64 }\nimpl Channel { func pop(view self) -> u64 { return self.n } }\nfunc f(c: view[Channel]) -> u64 { return c.pop() }", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := resolveSrc(t, head+tc.src+"\n")
			if tc.want == "" {
				if len(p.Diags) != 0 {
					t.Fatal(codes(p))
				}
				return
			}
			if len(p.Diags) != 1 || string(p.Diags[0].Code) != tc.want {
				t.Fatalf("got %s, want one %s", codes(p), tc.want)
			}
		})
	}
	// A typo is not corrected to a method the caller may not use.
	p := resolveSrc(t, head+"func f(c: view[sync.Channel[u64]]) { c.putt(1u64) }\n")
	if len(p.Diags) != 1 || p.Diags[0].Code != "NAME_UNRESOLVED" || p.Diags[0].Fix != nil {
		t.Fatalf("got %+v", p.Diags)
	}
}

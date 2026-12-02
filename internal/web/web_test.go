package web

import "testing"

func TestVersionImports(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`import { api } from "../api.js";`, `import { api } from "../api.js?v=t1";`},
		{`import { S } from './store.js'`, `import { S } from './store.js?v=t1'`},
		{`const m = await import("./views/live.js")`, `const m = await import("./views/live.js?v=t1")`},
		{`import "./boot.js?v=old"`, `import "./boot.js?v=old"`},
		{`import x from "preact"`, `import x from "preact"`},
	}
	for _, c := range cases {
		got := string(versionImports([]byte(c.in), "t1"))
		if got != c.want {
			t.Fatalf("versionImports(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

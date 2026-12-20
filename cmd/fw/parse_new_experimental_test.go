package main

import "testing"

func TestParseNewFlagsExperimental(t *testing.T) {
	testCases := []struct {
		name string
		args []string
		proj string
		tmpl string
		want bool
	}{
		{name: "default template", args: []string{"my-app", "--experimental"}, proj: "my-app", want: true},
		{name: "explicit template", args: []string{"my-app", "--template=local-first", "--experimental"}, proj: "my-app", tmpl: "local-first", want: true},
		{name: "crud shorthand", args: []string{"crud", "--table", "tasks", "--experimental"}, proj: "tasks", tmpl: "crud", want: true},
		{name: "absent", args: []string{"my-app"}, proj: "my-app", want: false},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			proj, opts, errMsg := parseNewFlags(tc.args)
			if errMsg != "" {
				t.Fatalf("parseNewFlags(%v) errMsg = %q", tc.args, errMsg)
			}
			if proj != tc.proj || opts.Experimental != tc.want {
				t.Fatalf("got proj=%q experimental=%v, want proj=%q experimental=%v", proj, opts.Experimental, tc.proj, tc.want)
			}
			if tc.tmpl != "" && opts.Template != tc.tmpl {
				t.Fatalf("got template=%q, want %q", opts.Template, tc.tmpl)
			}
		})
	}
}

package configpath

import "testing"

func TestExpand(t *testing.T) {
	for _, test := range []struct{ p, home, want string }{
		{"~", "/tmp/who", "/tmp/who"}, {"~/a/../b", "/tmp/who", "/tmp/who/b"},
		{"/tmp//a/", "", "/tmp/a"}, {"~other/file", "/tmp/who", ""}, {"~/a", "", ""}, {"~/a", "relative", ""}, {"/a\x00b", "", ""},
	} {
		got, err := Expand(test.p, test.home)
		if got != test.want || (err != nil) != (test.want == "") {
			t.Errorf("Expand(%q,%q)=%q, %v", test.p, test.home, got, err)
		}
	}
}

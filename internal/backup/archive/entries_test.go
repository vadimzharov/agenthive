package archive

import (
	"archive/tar"
	"testing"
)

func TestValidateEntry(t *testing.T) {
	cases := []struct {
		hdr tar.Header
		ok  bool
	}{
		{tar.Header{Name: "objects/AgentInstance/a.json", Typeflag: tar.TypeReg}, true},
		{tar.Header{Name: "volumes/config/", Typeflag: tar.TypeDir}, true},
		{tar.Header{Name: "volumes/config/.bashrc", Typeflag: tar.TypeReg}, true},
		{tar.Header{Name: "volumes/config/l", Typeflag: tar.TypeSymlink, Linkname: "../../anything"}, true}, // checked by LinkWithin
		{tar.Header{Name: "volumes/config/h", Typeflag: tar.TypeLink, Linkname: "volumes/config/.bashrc"}, true},
		{tar.Header{Name: "", Typeflag: tar.TypeReg}, false},
		{tar.Header{Name: "/abs", Typeflag: tar.TypeReg}, false},
		{tar.Header{Name: "..", Typeflag: tar.TypeDir}, false},
		{tar.Header{Name: "../x", Typeflag: tar.TypeReg}, false},
		{tar.Header{Name: "a/../../x", Typeflag: tar.TypeReg}, false},
		{tar.Header{Name: "a/../b", Typeflag: tar.TypeReg}, false},
		{tar.Header{Name: "./a", Typeflag: tar.TypeReg}, false},
		{tar.Header{Name: "a//b", Typeflag: tar.TypeReg}, false},
		{tar.Header{Name: ".", Typeflag: tar.TypeDir}, false},
		{tar.Header{Name: "a\\..\\b", Typeflag: tar.TypeReg}, false},
		{tar.Header{Name: "a\x00b", Typeflag: tar.TypeReg}, false},
		{tar.Header{Name: "dev/null", Typeflag: tar.TypeChar}, false},
		{tar.Header{Name: "blk", Typeflag: tar.TypeBlock}, false},
		{tar.Header{Name: "fifo", Typeflag: tar.TypeFifo}, false},
		{tar.Header{Name: "h", Typeflag: tar.TypeLink, Linkname: "../x"}, false},
		{tar.Header{Name: "h", Typeflag: tar.TypeLink, Linkname: "/etc/passwd"}, false},
		{tar.Header{Name: "s", Typeflag: tar.TypeSymlink}, false},
	}
	for _, c := range cases {
		err := ValidateEntry(&c.hdr)
		if (err == nil) != c.ok {
			t.Errorf("%q (type %q, link %q): err = %v, want ok=%v", c.hdr.Name, c.hdr.Typeflag, c.hdr.Linkname, err, c.ok)
		}
	}
}

func TestLinkWithin(t *testing.T) {
	root := "volumes/workspace"
	cases := []struct {
		name, target string
		ok           bool
	}{
		{"volumes/workspace/a/link", "../b", true},
		{"volumes/workspace/a/link", "b/c", true},
		{"volumes/workspace/link", ".", true},
		{"volumes/workspace/a/link", "../../config/x", false},
		{"volumes/workspace/link", "../workspace2/x", false},
		{"volumes/workspace/link", "/etc/passwd", false},
		{"volumes/workspace/link", "", false},
	}
	for _, c := range cases {
		if got := LinkWithin(root, c.name, c.target); got != c.ok {
			t.Errorf("LinkWithin(%q, %q) = %v, want %v", c.name, c.target, got, c.ok)
		}
	}
	if !Within("volumes/data", "volumes/data/x/") || Within("volumes/data", "volumes/data2/x") {
		t.Error("Within")
	}
}

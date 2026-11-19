package instances

import "testing"

func TestStripANSI(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "no escapes",
			in:   "hello world\n",
			want: "hello world\n",
		},
		{
			name: "CSI color codes",
			in:   "\x1b[31mred\x1b[0m text",
			want: "red text",
		},
		{
			name: "CSI private params",
			in:   "\x1b[?25lhidden\x1b[?25h",
			want: "hidden",
		},
		{
			name: "CSI cursor movement",
			in:   "line\x1b[2K clear\x1b[A up",
			want: "line clear up",
		},
		{
			name: "CSI bold and underline",
			in:   "\x1b[1mbold\x1b[22m \x1b[4munder\x1b[24m",
			want: "bold under",
		},
		{
			name: "OSC with BEL terminator",
			in:   "\x1b]0;window title\x07content",
			want: "content",
		},
		{
			name: "OSC with ST terminator",
			in:   "\x1b]0;window title\x1b\\content",
			want: "content",
		},
		{
			name: "charset selector",
			in:   "\x1b(Bnormal",
			want: "normal",
		},
		{
			name: "bare CR removal",
			in:   "spinner\r done",
			want: "spinner done",
		},
		{
			name: "CRLF preserved",
			in:   "line1\r\nline2",
			want: "line1\r\nline2",
		},
		{
			name: "complex mixed",
			in:   "\x1b[32m\x1b[1mOK\x1b[0m\r\n\x1b[33mwarning\x1b[0m\r\x1b[2K\x1b[31merr\x1b[0m\n",
			want: "OK\r\nwarningerr\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StripANSI(tt.in)
			if got != tt.want {
				t.Errorf("StripANSI(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

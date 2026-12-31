package jscomments

import (
	"strings"
	"testing"
)

func TestStripPage(t *testing.T) {
	const tick = "`"
	for _, c := range []struct{ name, in, want string }{
		{"comment lines", "a();\n// one\n\t  // two\nb();", "a();\n\n\nb();"},
		{"first and last line", "// one\na();\n// end", "\na();\n"},
		{"behind code", "a(); // stays\n", "a(); // stays\n"},
		{"line break after return", "return\n// x\na;", "return\n\na;"},
		{"CRLF", "a();\r\n// one\r\nb();\r\n", "a();\r\n\r\nb();\r\n"},
		{"lone CR ends a comment", "// one\ra();\n", "// one\ra();\n"},
		{"U+2028 ends a comment", "// one\u2028a();\n", "// one\u2028a();\n"},
		{"template string", "x = " + tick + "\n// text\n" + tick + ";\n// c\n", "x = " + tick + "\n// text\n" + tick + ";\n\n"},
		{"code inside a template", "x = " + tick + "a${ f({\n// c\nk: 1}) }\n// text\n" + tick + ";", "x = " + tick + "a${ f({\n\nk: 1}) }\n// text\n" + tick + ";"},
		{"template in a template", "x = " + tick + "${ " + tick + "\n// in\n" + tick + " }\n// out\n" + tick + "\n// c", "x = " + tick + "${ " + tick + "\n// in\n" + tick + " }\n// out\n" + tick + "\n"},
		{"escaped backtick", "x = " + tick + "\\" + tick + "\n// text\n" + tick, "x = " + tick + "\\" + tick + "\n// text\n" + tick},
		{"string over two lines", "x = 'a\\\n// text';\n// c", "x = 'a\\\n// text';\n"},
		{"string over two lines, CRLF", "x = 'a\\\r\n// text';\r\n// c", "x = 'a\\\r\n// text';\r\n"},
		{"URL in a string", "x = 'http://radio.example/';\n// c\ny = \"//cdn.example\";", "x = 'http://radio.example/';\n\ny = \"//cdn.example\";"},
		{"quotes in a comment", "a(); // don't\n// it's `\nb();", "a(); // don't\n\nb();"},
		{"block comment", "a();\n  /* one\n// two\n\n three */ \n// c\nb();", "a();\n\n\n\n\n\nb();"},
		{"block comment, CRLF", "a();\r\n/* one\r\ntwo */\r\nb();", "a();\r\n\r\n\r\nb();"},
		{"block comment after return", "return\n/* x */\na;", "return\n\na;"},
		{"block comments beside code", "a(); /* one\n two */\n/* x */ b();\nc(/* d */);", "a(); /* one\n two */\n/* x */ b();\nc(/* d */);"},
		{"two block comments on one line", "/* a */ /* b */\n", "/* a */ /* b */\n"},
		{"block comment inside a template", "x = " + tick + "\n/* text */\n${ f(\n/* c */\n1) }" + tick + ";", "x = " + tick + "\n/* text */\n${ f(\n\n1) }" + tick + ";"},
		{"block licence", "/* one */\n\n/*\n * Copyright Someone\n */\na();\n/*! keep */", "\n\n/*\n * Copyright Someone\n */\na();\n/*! keep */"},
		{"backtick in a regex", "x = /[`/]/;\n// c\ny = /`/g;\n// d", "x = /[`/]/;\n\ny = /`/g;\n"},
		{"regex after a keyword", "return /'/;\n// c", "return /'/;\n"},
		{"regex as an argument", "s.replace(/\\/\\/`/g, '');\n// c", "s.replace(/\\/\\/`/g, '');\n"},
		{"division", "x = a / b; y = (c) / 2; z = d[0] / '`'.length;\n// c", "x = a / b; y = (c) / 2; z = d[0] / '`'.length;\n"},
		{"division after a parenthesis", "x = (a) / 2 + (b) / 2; // half\ny = (c)/2;\n// c", "x = (a) / 2 + (b) / 2; // half\ny = (c)/2;\n"},
		{"division by a regex value", "x = /a/ / 2 / 3;\n// c", "x = /a/ / 2 / 3;\n"},
		{"arrows that are no comment", "while (n-->0) a();\nx = '<!--';\n// c", "while (n-->0) a();\nx = '<!--';\n"},
		{"division by a property named like a keyword", "x = o.in / 2; y = '/`';\n// c", "x = o.in / 2; y = '/`';\n"},
		{"licence", "// one\n\n// Copyright Someone\n// more of it\na();\n// c", "\n\n// Copyright Someone\n// more of it\na();\n"},
		{"licence by name", "// MIT, by Someone\na();\n/* based on code by Someone */\n// mit x\n\n// submit\n", "// MIT, by Someone\na();\n/* based on code by Someone */\n// mit x\n\n\n"},
		{"directive", "a();\n//# sourceURL=x.js", "a();\n//# sourceURL=x.js"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := StripPage([]byte("<p>\n// text\n</p><script>" + c.in + "</script>\n// text"))
			if err != nil {
				t.Fatal(err)
			}
			if want := "<p>\n// text\n</p><script>" + c.want + "</script>\n// text"; string(got) != want {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
}

func TestStripPageStyleSheet(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"comment lines", "a{b:c}\n/* one\n   two */\n\t/* three */\nd{e:f}", "a{b:c}\n\n\n\nd{e:f}"},
		{"between two parts of a selector", "a\n/* x */\nb{c:d}", "a\n\nb{c:d}"},
		{"beside a rule", "a{b:c} /* x\n y */\n/* z */ d{e:f}", "a{b:c} /* x\n y */\n/* z */ d{e:f}"},
		{"quotes in a comment", "/* don't */\na{b:'c'}\n/* it's \" */", "\na{b:'c'}\n"},
		{"string over two lines", "a{content:'b\\\n/* x */\\\n'}\n/* y */", "a{content:'b\\\n/* x */\\\n'}\n"},
		{"unquoted url", "a{b:url(http://radio.example/*.png)}\n/* x */", "a{b:url(http://radio.example/*.png)}\n"},
		{"quoted url", "a{b:url( \")/*\" )}\n/* x */", "a{b:url( \")/*\" )}\n"},
		{"slashes are no comment", "// a\nb{c:d}", "// a\nb{c:d}"},
		{"licence", "/* SPDX-License-Identifier: MIT */\na{b:c}\n/* x */", "/* SPDX-License-Identifier: MIT */\na{b:c}\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := StripPage([]byte("<style>" + c.in + "</style>\n<p>\n/* text */\n</p>"))
			if err != nil {
				t.Fatal(err)
			}
			if want := "<style>" + c.want + "</style>\n<p>\n/* text */\n</p>"; string(got) != want {
				t.Errorf("got  %q\nwant %q", got, want)
			}
		})
	}
	for _, body := range []string{"/* a", "a{b:'c\n'}", "a{b:url(c"} {
		if _, err := StripPage([]byte("<style>" + body + "</style>")); err == nil {
			t.Errorf("no error for %q", body)
		}
	}
	const other = "<style type=\"text/x\">\n/* a */\n</style>"
	if got, err := StripPage([]byte(other)); err != nil || string(got) != other {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestStripPageLeavesOtherScriptsAlone(t *testing.T) {
	const page = "<script type=\"application/json\">\n// data\n</script>"
	if got, err := StripPage([]byte(page)); err != nil || string(got) != page {
		t.Errorf("got %q, %v", got, err)
	}
	got, err := StripPage([]byte("<script>\n// a\n</script><SCRIPT type=module>\n// b\n</SCRIPT>"))
	if err != nil || strings.Contains(string(got), "//") {
		t.Errorf("got %q, %v", got, err)
	}
}

func TestStripPageSkipsTagsInHTMLComments(t *testing.T) {
	const in = "<!-- a <style>\n and a <script> -->\n<p>\n// text\n</p><script>\n// c\na();</script>"
	want := strings.Replace(in, "// c", "", 1)
	if got, err := StripPage([]byte(in)); err != nil || string(got) != want {
		t.Errorf("got %q, %v", got, err)
	}
}

// What it cannot read must fail the generator, not ship a guess.
func TestStripPageRefusesWhatItCannotRead(t *testing.T) {
	for _, body := range []string{"x = `", "x = `${a", "x = 'a\n'", "/* a", "a();",
		"if (a) /``/.test(b);\n// c", "x = (a)/b/c;", "a(); <!-- b", "a();\n --> b"} {
		page := "<script>" + body + "</script>"
		if body == "a();" {
			page = "<script>" + body
		}
		if _, err := StripPage([]byte(page)); err == nil {
			t.Errorf("no error for %q", page)
		}
	}
}

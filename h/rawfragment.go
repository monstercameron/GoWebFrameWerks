package h

import (
	"strings"

	"github.com/monstercameron/GoWebFrameWerks/internal/errcode"
	"github.com/monstercameron/GoWebFrameWerks/internal/view"
	"github.com/monstercameron/GoWebFrameWerks/sanitize"
)

// rawFragmentStart and rawFragmentEnd bracket the markup of a RawFragment. The
// server writes them around the sanitized HTML, and the client inserts them with
// it, so the run of nodes has comment anchors in the DOM.
const (
	rawFragmentStart = "<!--fw:rf-->"
	rawFragmentEnd   = "<!--/fw:rf-->"
)

// RawFragment renders sanitized HTML as children of the element it is placed in,
// with no wrapper element. It is the way to put a run of prose between components
// without a <div style="display: contents"> around it. The markup is parsed into
// the parent, so the nodes are children of the parent, and styles such as
// [data-prose] > * apply to them directly.
//
// Like RawHTML, RawFragment takes only sanitize.SafeHTML, from sanitize.HTML or
// sanitize.TrustedHTML. The server writes the markup between comment markers.
// The client parses it in a template and inserts the nodes, and If, For and keyed
// moves replace or remove them as a run. Hydration treats the run like RawHTML.
//
// The markup must not be able to forge or break its markers. A fragment is
// rejected, with FW-SEC-UNSAFE-ATTR, when its markup:
//   - has a comment that contains the marker name "fw:rf" in any case;
//   - has a "<" that does not start a tag, an end tag, or a comment, or a
//     comment or tag that does not close;
//   - names a raw-text, template or document element (script, style, textarea,
//     title, xmp, iframe, noembed, noframes, noscript, plaintext, template,
//     html, head, body, frameset, frame);
//   - closes an element that is not open, or leaves one open at the end, so the
//     markers stay at the fragment's level;
//   - has a self-closing tag ("<br/>"), which the sanitizer never emits.
//
// Comments are allowed, including ones that look like framework markers such as
// <!--$-->, because nothing here reads comments back. sanitize.HTML output always
// passes these rules.
//
// A dev build panics on a rejected fragment, and a production build renders
// nothing.
func RawFragment(safe sanitize.SafeHTML) Node {
	body := safe.String()
	if !fragmentMarkupOK(body) {
		if !isProduction {
			panic(errcode.New(errcode.SecUnsafeAttr, "h.RawFragment: the markup would break the fragment markers", nil))
		}
		return None()
	}
	return view.RawHTMLNode{HTML: rawFragmentStart + body + rawFragmentEnd}
}

// fragmentRawText names the elements whose content is not parsed as markup, or
// whose content lives outside the fragment. A fragment may not open one.
var fragmentRawText = map[string]bool{
	"script": true, "style": true, "textarea": true, "title": true, "xmp": true,
	"iframe": true, "noembed": true, "noframes": true, "noscript": true,
	"plaintext": true, "template": true, "html": true, "head": true, "body": true,
	"frameset": true, "frame": true,
}

// fragmentVoid names the elements that never have an end tag.
var fragmentVoid = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "param": true,
	"source": true, "track": true, "wbr": true,
}

// fragmentMarkupOK reports whether body is balanced markup that cannot close the
// fragment early or hide its end marker. It is a conservative scan, not a full
// HTML parser: a construct it does not understand is rejected, never accepted.
func fragmentMarkupOK(body string) bool {
	var open []string
	for i := 0; i < len(body); {
		lt := strings.IndexByte(body[i:], '<')
		if lt < 0 {
			break
		}
		i += lt
		rest := body[i+1:]
		if strings.HasPrefix(rest, "!--") {
			end := strings.Index(rest[3:], "-->")
			if end < 0 {
				return false
			}
			comment := rest[3 : 3+end]
			// A comment closes early at "--!>" or at a leading ">", which the
			// scan would not see, so both are refused.
			if strings.Contains(comment, "--!") || strings.Contains(comment, ">") || strings.HasPrefix(comment, "-") {
				return false
			}
			// A comment that names the marker could be read as one, so the name
			// is refused in comments. Text may say it freely.
			if strings.Contains(strings.ToLower(comment), "fw:rf") {
				return false
			}
			i += 1 + 3 + end + 3
			continue
		}
		closing := strings.HasPrefix(rest, "/")
		if closing {
			rest = rest[1:]
		}
		n := 0
		for n < len(rest) && (isASCIIAlnum(rest[n]) || rest[n] == '-') {
			n++
		}
		if n == 0 || !isASCIILetter(rest[0]) {
			return false
		}
		name := strings.ToLower(rest[:n])
		if fragmentRawText[name] {
			return false
		}
		gt, ok := tagEnd(body, i+1)
		if !ok {
			return false
		}
		selfClosing := body[gt-1] == '/'
		if closing {
			if len(open) == 0 || open[len(open)-1] != name {
				return false
			}
			open = open[:len(open)-1]
		} else {
			if selfClosing {
				return false
			}
			if !fragmentVoid[name] {
				open = append(open, name)
			}
		}
		i = gt + 1
	}
	return len(open) == 0
}

// tagEnd returns the index of the ">" that closes the tag whose body starts at
// start, skipping quoted attribute values. It reports false when the tag does
// not close.
func tagEnd(body string, start int) (int, bool) {
	var quote byte
	for j := start; j < len(body); j++ {
		c := body[j]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return j, true
		}
	}
	return 0, false
}

func isASCIILetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func isASCIIAlnum(c byte) bool { return isASCIILetter(c) || (c >= '0' && c <= '9') }

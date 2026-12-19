package jsoup

import "strings"

type tagInfo struct{ block, formatBlock, empty, preserve, known bool }

var (
	tags        = map[string]*tagInfo{}
	unknownTag  = &tagInfo{formatBlock: true}
	documentTag = &tagInfo{block: true, formatBlock: true}
)

func init() {
	set := func(names string, f func(*tagInfo)) {
		for _, n := range strings.Fields(names) {
			t := tags[n]
			if t == nil {
				t = &tagInfo{block: true, formatBlock: true, known: true}
				tags[n] = t
			}
			f(t)
		}
	}
	set(`html head body frameset script noscript style meta link title frame
		noframes section nav aside hgroup header footer p h1 h2 h3 h4 h5 h6
		ul ol pre div blockquote hr address figure figcaption form fieldset ins
		del dl dt dd li table caption thead tfoot tbody colgroup col tr th
		td video audio canvas details menu plaintext template article main
		svg math center template dir applet marquee listing`, func(t *tagInfo) {})
	set(`object base font tt i b u big small em strong dfn code samp kbd
		var cite abbr time acronym mark ruby rt rp rtc a img br wbr map q
		sub sup bdo iframe embed span input select textarea label button optgroup
		option legend datalist keygen output progress meter area param source track
		summary command device area basefont bgsound menuitem param source track
		data bdi s strike nobr rb text mi mo msup mn mtext`, func(t *tagInfo) { t.block, t.formatBlock = false, false })
	set(`meta link base frame img br wbr embed hr input keygen col command
		device area basefont bgsound menuitem param source track`, func(t *tagInfo) { t.empty = true })
	set(`title a p h1 h2 h3 h4 h5 h6 pre address li th td script style ins del s`, func(t *tagInfo) { t.formatBlock = false })
	set(`pre plaintext title textarea`, func(t *tagInfo) { t.preserve = true })
}

var foreignTags = map[string]string{"math": "math", "mi": "math", "mo": "math", "msup": "math", "mn": "math", "mtext": "math", "svg": "svg", "text": "svg"}

func lookupTag(name, ns string) *tagInfo {
	if t := tags[name]; t != nil && foreignTags[name] == ns {
		return t
	}
	return unknownTag
}

// preserves reports whether white space is kept under n, looking a few levels up.
func preserves(n *Node) bool {
	for i := 0; i < 6 && n != nil; i++ {
		if n.isElement() && n.tag.preserve {
			return true
		}
		n = n.Parent
	}
	return false
}

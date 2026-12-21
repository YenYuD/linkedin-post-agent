package card

import (
	"html"
	"html/template"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// Highlight returns code as escaped HTML with token classes for the card template.
// lang names the language; when it is empty or unknown the language is guessed.
func Highlight(code, lang string) template.HTML {
	l := lexers.Get(lang)
	if l == nil {
		l = lexers.Analyse(code)
	}
	if l == nil {
		return template.HTML(html.EscapeString(code))
	}
	it, err := chroma.Coalesce(l).Tokenise(nil, code)
	if err != nil {
		return template.HTML(html.EscapeString(code))
	}
	var b strings.Builder
	prev := ""
	for t := it(); t != chroma.EOF; t = it() {
		v := html.EscapeString(t.Value)
		c := tokenClass(t.Type)
		// Lexers sometimes miss these: a number after "key:" in TypeScript is read as a
		// type, and a method like .get() as a keyword.
		switch {
		case isNumber(t.Value):
			c = "tn"
		case strings.HasSuffix(strings.TrimSpace(prev), ".") && (c == "tk" || c == "tt"):
			c = ""
		}
		if strings.TrimSpace(t.Value) != "" {
			prev = t.Value
		}
		if c != "" {
			b.WriteString(`<span class="` + c + `">` + v + `</span>`)
		} else {
			b.WriteString(v)
		}
	}
	return template.HTML(b.String())
}

func tokenClass(t chroma.TokenType) string {
	switch {
	case t.InCategory(chroma.Comment):
		return "tc"
	case t == chroma.KeywordType || t == chroma.NameClass || t == chroma.NameBuiltinPseudo:
		return "tt"
	case t.InCategory(chroma.Keyword):
		return "tk"
	case t.InSubCategory(chroma.LiteralString):
		return "ts"
	case t.InSubCategory(chroma.LiteralNumber):
		return "tn"
	case t == chroma.NameFunction || t == chroma.NameBuiltin:
		return "tf"
	}
	return ""
}

func isNumber(s string) bool {
	digit := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			digit = true
		case r != '.' && r != '_':
			return false
		}
	}
	return digit
}

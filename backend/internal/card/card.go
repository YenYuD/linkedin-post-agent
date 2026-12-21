// Package card turns a post's card fields into the share image template.
package card

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"strings"
	"unicode/utf8"
)

const (
	MaxTitleRunes = 30
	MaxPointRunes = 25
	MinPoints     = 2
	MaxPoints     = 3
	MaxCodeLines  = 8
	MaxCodeRunes  = 70
	MaxTagRunes   = 24
	MaxLangRunes  = 20
)

type Card struct {
	Title  string   `json:"title"`
	Points []string `json:"points"`
	Code   string   `json:"code"`
	Tag    string   `json:"tag"`
	// Lang names the code's language for highlighting; empty means guess.
	Lang string `json:"lang,omitempty"`
}

var ErrInvalid = errors.New("invalid card")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func (c Card) Validate() error {
	lines := strings.Split(c.Title, "\n")
	if len(lines) > 2 {
		return invalid("標題最多只能有一個換行")
	}
	if n := utf8.RuneCountInString(strings.Join(lines, "")); n == 0 || n > MaxTitleRunes {
		return invalid("標題要 1～%d 字，現在 %d 字", MaxTitleRunes, n)
	}
	if len(c.Points) < MinPoints || len(c.Points) > MaxPoints {
		return invalid("重點要 %d～%d 條，現在 %d 條", MinPoints, MaxPoints, len(c.Points))
	}
	for i, p := range c.Points {
		if n := utf8.RuneCountInString(strings.TrimSpace(p)); n == 0 || n > MaxPointRunes {
			return invalid("第 %d 條重點要 1～%d 字，現在 %d 字", i+1, MaxPointRunes, n)
		}
	}
	if c.Code != "" {
		code := strings.Split(c.Code, "\n")
		if len(code) > MaxCodeLines {
			return invalid("程式碼最多 %d 行，現在 %d 行", MaxCodeLines, len(code))
		}
		for i, l := range code {
			if n := utf8.RuneCountInString(l); n > MaxCodeRunes {
				return invalid("程式碼第 %d 行最多 %d 字元，現在 %d 字元", i+1, MaxCodeRunes, n)
			}
		}
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(c.Tag)); n == 0 || n > MaxTagRunes {
		return invalid("標籤要 1～%d 字，現在 %d 字", MaxTagRunes, n)
	}
	if n := utf8.RuneCountInString(c.Lang); n > MaxLangRunes {
		return invalid("語言名稱最多 %d 字元", MaxLangRunes)
	}
	return nil
}

//go:embed card.html.tmpl
var tmplSrc string

var tmpl = template.Must(template.New("card").Parse(tmplSrc))

// HTML fills the template. Every field is escaped by html/template, and the code by
// Highlight.
func HTML(c Card) ([]byte, error) {
	var b bytes.Buffer
	err := tmpl.Execute(&b, struct {
		Card
		TitleLines []string
		CodeHTML   template.HTML
	}{c, strings.Split(c.Title, "\n"), Highlight(c.Code, c.Lang)})
	return b.Bytes(), err
}

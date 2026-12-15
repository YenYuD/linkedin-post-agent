package notify

import (
	"net/url"
	"strings"
)

const subjectPrefix = "該發 LinkedIn 了"
const subjectMaxRunes = 40

// ShareURL opens LinkedIn's composer with the content prefilled.
func ShareURL(content string) string {
	// %20 instead of + for spaces, matching encodeURIComponent on the frontend.
	return "https://www.linkedin.com/feed/?shareActive=true&text=" + strings.ReplaceAll(url.QueryEscape(content), "+", "%20")
}

func Subject(content string) string {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		r := []rune(line)
		if len(r) > subjectMaxRunes {
			line = string(r[:subjectMaxRunes]) + "…"
		}
		return subjectPrefix + "：" + line
	}
	return subjectPrefix
}

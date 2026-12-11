package text

import (
	"regexp"
	"strings"
)

// dsml は DeepSeek の道具呼び出しが本文に漏れた印。
var dsml = regexp.MustCompile(`(?i)(DSML|tool[_\s▁]*calls|invoke\s+name\s*=|<｜[^｜\n]{0,40}｜)`)

// secret は投稿前に潰す、それらしい秘密。
var secret = regexp.MustCompile(`(?i)(?:sk-[A-Za-z0-9]{16,}|AKIA[0-9A-Z]{16}|ghp_[A-Za-z0-9]{20,}|xox[baprs]-[A-Za-z0-9-]{10,}|eyJ[A-Za-z0-9_-]{20,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}|[MN][A-Za-z\d]{23,}\.[A-Za-z\d_-]{6}\.[A-Za-z\d_-]{27,})`)

// Guard は道具呼び出しの漏れを落とし、秘密らしい文字列を隠す。
// leak が真のとき本文は空で、呼び出し側は投稿しない。
func Guard(s string) (string, bool) {
	if strings.TrimSpace(s) == "" {
		return "", false
	}
	if dsml.MatchString(s) {
		return "", true
	}
	return RedactSecrets(s), false
}

// RedactSecrets masks secret-looking tokens. It does not drop the rest of the text.
func RedactSecrets(s string) string {
	return secret.ReplaceAllString(s, "***")
}

// HasSecret reports whether s matches the secret-mask patterns.
func HasSecret(s string) bool {
	return secret.MatchString(s)
}

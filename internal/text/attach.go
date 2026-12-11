package text

import (
	"strings"
	"unicode/utf8"
)

// longFence は、この字数を超えるコードブロックをファイルにする目安。
const longFence = 1500

// discordLimit は、これを超える本文を Discord が複数メッセージに割る字数。
const discordLimit = 2000

// File はメモリ上の添付。ディスクには書かない。
type File struct {
	Name string
	Body []byte
	// Page は HTML。既定では画像にし、ファイルを頼まれたときだけ元も渡す。
	Page bool
}

// unaskedLines は、頼まれていないのにファイルにしたときの一言。
// 「頼まれたわけではないけど、ファイルの方がいいと判断した」という意味。
var unaskedLines = []string{
	"ファイルにしといたわよ",
	"長かったから、あたしがファイルにしといたわ",
	"本文だと邪魔だから、ファイルにしといたのよ",
	"頼まれてないけど、あたしがファイルにしといたわ",
}

// askedLines は、ファイルや画像を頼まれて本文が空のときの一言。
// 自分の判断でファイルにした、とは読ませない。
var askedLines = []string{
	"ほら、これよ",
	"あたしが書いたわ",
	"はい、受け取んなさい",
	"これでいいでしょ",
}

func pickLine(seed string, lines []string) string {
	if seed == "" {
		seed = "file"
	}
	n := 0
	for _, r := range seed {
		n += int(r)
	}
	if n < 0 {
		n = -n
	}
	return lines[n%len(lines)]
}

// UnaskedLine は、頼まれていない添付に添える一言。
func UnaskedLine(seed string) string { return pickLine(seed, unaskedLines) }

// AskedLine は、頼まれた添付で本文が空のときの一言。
func AskedLine(seed string) string { return pickLine(seed, askedLines) }

// IsUnaskedLine は、頼まれていない添付の口上かどうかを返す。
func IsUnaskedLine(s string) bool {
	for _, line := range unaskedLines {
		if strings.Contains(s, line) {
			return true
		}
	}
	return false
}

// IsAskedLine は、頼まれた添付の空本文用の口上かどうかを返す。
func IsAskedLine(s string) bool {
	for _, line := range askedLines {
		if s == line {
			return true
		}
	}
	return false
}

// TakeFiles は、ファイルを頼まれたとき、または長いコードブロックを、添付に取り分ける。
// 頼まれていない添付には、ファイルにした判断を一言添える。頼まれた添付には足さない。
// AsksImage は、画像として渡してほしい頼みかどうかを返す。
func AsksImage(s string) bool {
	s = strings.ToLower(s)
	for _, k := range []string{"画像", "絵", "png", "イラスト", "描いて"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// WantsSource は、ファイルやソース、コードを明示された頼み。
func WantsSource(s string) bool {
	if asksFile(s) {
		return true
	}
	s = strings.ToLower(s)
	for _, k := range []string{"svg", "ソース", "source", "コード"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// NoteImageFailed は、画像にできなかったときの一言。ファイルを頼まれたときは、しといた、とは言わない。
func NoteImageFailed(speech string, askedFile bool) string {
	line := "あたしじゃ画像にできなかったから、HTMLにしといたわ"
	if askedFile || mentionsAttachment(speech) {
		line = "あたしじゃ画像にはならなかったわ"
	}
	speech = strings.TrimSpace(speech)
	if speech == "" {
		return line
	}
	if strings.Contains(speech, "画像には") || strings.Contains(speech, "画像にできなかった") {
		return speech
	}
	return speech + "\n" + line
}

func TakeFiles(request, reply string) (string, []File) {
	pieces := scanFences(reply)
	want := asksFile(request)
	image := AsksImage(request)
	var files []File
	var b strings.Builder
	names := map[string]int{}
	for _, p := range pieces {
		if !p.code {
			b.WriteString(p.text)
			continue
		}
		if body, ok := pageOf(image, p.lang, p.text); ok {
			name := uniqueName("index.html", names)
			files = append(files, File{Name: name, Body: []byte(body), Page: true})
			continue
		}
		if !takeFence(want, p.lang, p.text) {
			b.WriteString(p.raw)
			continue
		}
		name := uniqueName(fileName(p.lang, p.text), names)
		files = append(files, File{Name: name, Body: []byte(p.text)})
	}
	if len(files) == 0 {
		if utf8.RuneCountInString(reply) > discordLimit && hasMarkup(reply) {
			return markupOverflow(request, reply)
		}
		return reply, nil
	}
	speech := strings.TrimSpace(b.String())
	plain := 0
	for _, f := range files {
		if !f.Page {
			plain++
		}
	}
	if plain == 0 {
		if speech == "" {
			speech = AskedLine(request)
		}
		return capImage(request, speech, files)
	}
	if askedFor(request) {
		if speech == "" {
			speech = AskedLine(request)
		}
		return capImage(request, speech, files)
	}
	if mentionsAttachment(speech) {
		return capImage(request, speech, files)
	}
	line := UnaskedLine(request)
	if speech == "" {
		return capImage(request, line, files)
	}
	return capImage(request, speech+"\n"+line, files)
}

func capImage(request, speech string, files []File) (string, []File) {
	if !AsksImage(request) || !hasPage(files) {
		return speech, files
	}
	if shortVoice(speech) {
		return speech, files
	}
	return AskedLine(request), files
}

func hasPage(files []File) bool {
	for _, f := range files {
		if f.Page {
			return true
		}
	}
	return false
}

func shortVoice(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.Contains(s, "\n") || strings.Contains(s, "。") {
		return false
	}
	if utf8.RuneCountInString(s) > 40 {
		return false
	}
	for _, bad := range []string{"です", "ます", "ました", "ください", "ません"} {
		if strings.Contains(s, bad) {
			return false
		}
	}
	return true
}

func markupOverflow(request, reply string) (string, []File) {
	body := reply
	low := strings.ToLower(reply)
	if !strings.Contains(low, "<html") && !strings.Contains(low, "<!doctype") && strings.Contains(low, "<svg") {
		body = wrapSVG(reply)
	}
	files := []File{{Name: "index.html", Body: []byte(body), Page: true}}
	if askedFor(request) {
		return AskedLine(request), files
	}
	return UnaskedLine(request), files
}

func hasMarkup(s string) bool {
	low := strings.ToLower(s)
	for _, k := range []string{"<svg", "<html", "<!doctype", "<path", "<style", "<div", "<main"} {
		if strings.Contains(low, k) {
			return true
		}
	}
	return false
}

func askedFor(s string) bool {
	return asksFile(s) || AsksImage(s)
}

func mentionsAttachment(s string) bool {
	s = strings.ToLower(s)
	for _, k := range []string{"ファイル", "添付", "download", "attachment"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

func asksFile(s string) bool {
	s = strings.ToLower(s)
	for _, k := range []string{"ファイル", "添付", "ダウンロード", "download", "attachment"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

func pageOf(image bool, lang, body string) (string, bool) {
	if strings.TrimSpace(body) == "" {
		return "", false
	}
	lang = normLang(lang)
	low := strings.ToLower(body)
	if lang == "html" || lang == "htm" || strings.Contains(low, "<html") || strings.Contains(low, "<!doctype") {
		return body, true
	}
	if image && (lang == "svg" || strings.Contains(low, "<svg")) {
		return wrapSVG(body), true
	}
	return "", false
}

func wrapSVG(svg string) string {
	return "<!DOCTYPE html><html><head><meta charset=\"utf-8\"></head><body style=\"margin:0;background:#F7F6F2\">" + svg + "</body></html>"
}

func takeFence(want bool, lang, body string) bool {
	lang = normLang(lang)
	if body == "" {
		return false
	}
	if want && (lang != "" || looksLikeCode(body)) {
		return true
	}
	if utf8.RuneCountInString(body) < longFence {
		return false
	}
	return codeLang(lang) || looksLikeCode(body)
}

func looksLikeCode(body string) bool {
	s := strings.ToLower(body)
	return strings.Contains(s, "<html") || strings.Contains(s, "<svg") || strings.Contains(s, "<!doctype") || strings.Contains(s, "<style")
}

func codeLang(lang string) bool {
	switch normLang(lang) {
	case "html", "htm", "svg", "css", "js", "javascript", "jsx", "ts", "tsx",
		"py", "python", "go", "json", "xml", "md", "markdown", "sh", "bash",
		"sql", "yaml", "yml", "rs", "rust", "java", "kt", "php", "rb", "ruby",
		"c", "cpp", "h", "cs", "txt":
		return true
	default:
		return false
	}
}

func normLang(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if i := strings.IndexAny(lang, " \t{"); i >= 0 {
		lang = lang[:i]
	}
	return lang
}

func fileName(lang, body string) string {
	switch normLang(lang) {
	case "html", "htm":
		return "index.html"
	case "svg":
		return "image.svg"
	case "css":
		return "style.css"
	case "js", "javascript":
		return "script.js"
	case "jsx":
		return "script.jsx"
	case "ts":
		return "script.ts"
	case "tsx":
		return "script.tsx"
	case "py", "python":
		return "main.py"
	case "go":
		return "main.go"
	case "json":
		return "data.json"
	case "xml":
		return "data.xml"
	case "md", "markdown":
		return "note.md"
	case "sh", "bash":
		return "script.sh"
	case "sql":
		return "query.sql"
	case "yaml", "yml":
		return "data.yml"
	case "rs", "rust":
		return "main.rs"
	case "java":
		return "Main.java"
	case "":
		if strings.Contains(strings.ToLower(body), "<svg") {
			return "image.svg"
		}
		if looksLikeCode(body) {
			return "index.html"
		}
		return "file.txt"
	default:
		return "file." + normLang(lang)
	}
}

func uniqueName(name string, seen map[string]int) string {
	seen[name]++
	if seen[name] == 1 {
		return name
	}
	dot := strings.LastIndex(name, ".")
	if dot <= 0 {
		return name + "-" + itoa(seen[name])
	}
	return name[:dot] + "-" + itoa(seen[name]) + name[dot:]
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

type piece struct {
	code bool
	lang string
	text string
	raw  string
}

func scanFences(s string) []piece {
	var out []piece
	var prose strings.Builder
	flush := func() {
		if prose.Len() == 0 {
			return
		}
		out = append(out, splitBareHTML(prose.String())...)
		prose.Reset()
	}
	i := 0
	for i < len(s) {
		rel := strings.Index(s[i:], "```")
		if rel < 0 {
			prose.WriteString(s[i:])
			break
		}
		at := i + rel
		prose.WriteString(s[i:at])
		after := s[at+3:]
		if strings.HasPrefix(after, "```") {
			prose.WriteString("```")
			i = at + 3
			continue
		}
		nl := strings.IndexByte(after, '\n')
		fence := strings.Index(after, "```")
		if nl >= 0 && (fence < 0 || nl < fence) {
			lang := strings.TrimSpace(after[:nl])
			bodyRest := after[nl+1:]
			end := strings.Index(bodyRest, "```")
			if end < 0 {
				prose.WriteString(s[at:])
				break
			}
			flush()
			body := bodyRest[:end]
			rawEnd := at + 3 + nl + 1 + end + 3
			out = append(out, piece{code: true, lang: lang, text: body, raw: s[at:rawEnd]})
			i = rawEnd
			continue
		}
		if fence > 0 {
			head := after[:fence]
			lang, body := splitInlineOpen(head)
			flush()
			rawEnd := at + 3 + fence + 3
			out = append(out, piece{code: true, lang: lang, text: body, raw: s[at:rawEnd]})
			i = rawEnd
			continue
		}
		prose.WriteString(s[at:])
		break
	}
	flush()
	return out
}

func splitInlineOpen(head string) (lang, body string) {
	i := 0
	for i < len(head) && isLangChar(head[i]) {
		i++
	}
	if i > 0 && i < len(head) && head[i] == '<' {
		return head[:i], head[i:]
	}
	return "", head
}

func isLangChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '+' || b == '#' || b == '-'
}

func splitBareHTML(s string) []piece {
	low := strings.ToLower(s)
	best := -1
	for i := 0; i < len(low); i++ {
		if htmlAt(low, i) && (best < 0 || i < best) {
			best = i
			break
		}
	}
	if best < 0 {
		return []piece{{text: s}}
	}
	endRel := strings.Index(low[best:], "</html>")
	var html, after string
	if endRel < 0 {
		html = s[best:]
	} else {
		end := best + endRel + len("</html>")
		html = s[best:end]
		after = s[end:]
	}
	var out []piece
	if best > 0 {
		out = append(out, piece{text: s[:best]})
	}
	out = append(out, piece{code: true, lang: "html", text: html, raw: html})
	if after != "" {
		out = append(out, splitBareHTML(after)...)
	}
	return out
}

func htmlAt(low string, i int) bool {
	if strings.HasPrefix(low[i:], "<!doctype") {
		return true
	}
	if !strings.HasPrefix(low[i:], "<html") {
		return false
	}
	rest := low[i+len("<html"):]
	if rest == "" {
		return true
	}
	switch rest[0] {
	case '>', ' ', '\n', '\t', '\r':
		return true
	default:
		return false
	}
}

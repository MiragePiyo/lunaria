package render

import "strings"

// frameCSS は、画面いっぱいのレイアウトを打ち消して中身の大きさにする。
const frameCSS = `<style id="ln-shot">html,body{margin:0!important;padding:0!important;height:auto!important;min-height:0!important;background:#F7F6F2!important}#ln-root{box-sizing:border-box!important;display:block!important;width:800px!important;max-width:900px!important;height:auto!important;min-height:0!important;margin:0!important;padding:24px!important;background:#F7F6F2!important}#ln-root>*{max-width:100%!important;margin-left:0!important;margin-right:0!important}</style>`

// prepareHTML は #ln-root を一つにして、その要素だけを撮れるようにする。
func prepareHTML(html string) string {
	low := strings.ToLower(html)
	rooted := strings.Contains(low, `id="ln-root"`) || strings.Contains(low, `id='ln-root'`)
	if !strings.Contains(low, "<html") && !strings.Contains(low, "<body") && !strings.Contains(low, "<!doctype") {
		inner := html
		if !rooted {
			inner = `<div id="ln-root">` + html + `</div>`
		}
		return "<!DOCTYPE html><html><head><meta charset=\"utf-8\">" + frameCSS + "</head><body>" + inner + "</body></html>"
	}
	html = injectStyle(html)
	if rooted {
		return html
	}
	return wrapBody(html)
}

func injectStyle(html string) string {
	if i := indexFold(html, "</head>"); i >= 0 {
		return html[:i] + frameCSS + html[i:]
	}
	if i := indexFold(html, "<body"); i >= 0 {
		return html[:i] + frameCSS + html[i:]
	}
	return frameCSS + html
}

func wrapBody(html string) string {
	i := indexFold(html, "<body")
	if i < 0 {
		return `<div id="ln-root">` + html + `</div>`
	}
	gt := strings.Index(html[i:], ">")
	if gt < 0 {
		return html
	}
	open := i + gt + 1
	close := indexFold(html, "</body>")
	if close < open {
		return html[:open] + `<div id="ln-root">` + html[open:] + `</div>`
	}
	return html[:open] + `<div id="ln-root">` + html[open:close] + `</div>` + html[close:]
}

func indexFold(s, sub string) int {
	return strings.Index(strings.ToLower(s), strings.ToLower(sub))
}

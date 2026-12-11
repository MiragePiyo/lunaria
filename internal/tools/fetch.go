package tools

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	readability "github.com/go-shiori/go-readability"
	"golang.org/x/net/html"
)

const maxPageBytes = 2 << 20

// FetchPage downloads one public page and returns a short extract.
func FetchPage(ctx context.Context, rawURL string) (string, error) {
	u, err := ValidateURL(ctx, rawURL)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "lunaria-bot/1.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9")
	client := &http.Client{
		Timeout: 15 * time.Second,
		Transport: &http.Transport{
			DialContext:         dialPublic,
			TLSHandshakeTimeout: 8 * time.Second,
			Proxy:               nil,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			_, err := ValidateURL(req.Context(), req.URL.String())
			return err
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("page status %d", resp.StatusCode)
	}
	ctype := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ctype, "pdf") || strings.Contains(ctype, "image/") {
		return "", fmt.Errorf("pdf and images are not extracted")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil {
		return "", err
	}
	if len(body) > maxPageBytes {
		body = body[:maxPageBytes]
	}
	if strings.Contains(ctype, "text/plain") || !strings.Contains(ctype, "html") && !strings.Contains(ctype, "xml") {
		return CompressPage("", string(body), nil, 3500), nil
	}
	article, err := readability.FromReader(strings.NewReader(string(body)), u)
	if err != nil {
		return CompressPage("", string(body), headings(string(body)), 3500), nil
	}
	text := article.TextContent
	if strings.TrimSpace(text) == "" {
		text = article.Excerpt
	}
	return CompressPage(article.Title, text, headings(article.Content), 3500), nil
}

func dialPublic(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if ip := net.ParseIP(host); ip != nil {
		if blockedIP(ip) {
			return nil, errBlockedAddress
		}
		var d net.Dialer
		return d.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
	}
	ips, err := LookupIP(ctx, host)
	if err != nil {
		return nil, err
	}
	for _, ip := range ips {
		if blockedIP(ip) {
			return nil, errBlockedAddress
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no address")
	}
	var d net.Dialer
	return d.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
}

// CompressPage keeps the title, a few headings, and a short excerpt.
func CompressPage(title, text string, heads []string, maxRunes int) string {
	if maxRunes <= 0 {
		maxRunes = 3500
	}
	title = strings.TrimSpace(title)
	text = strings.Join(strings.Fields(text), " ")
	var b strings.Builder
	if title != "" {
		b.WriteString("title: ")
		b.WriteString(truncate(title, 200))
		b.WriteByte('\n')
	}
	if len(heads) > 0 {
		b.WriteString("headings:\n")
		n := len(heads)
		if n > 12 {
			n = 12
		}
		for _, h := range heads[:n] {
			h = strings.TrimSpace(h)
			if h == "" {
				continue
			}
			b.WriteString("- ")
			b.WriteString(truncate(h, 80))
			b.WriteByte('\n')
		}
	}
	b.WriteString("excerpt: ")
	b.WriteString(truncate(text, maxRunes))
	return strings.TrimSpace(b.String())
}

func headings(fragment string) []string {
	if strings.TrimSpace(fragment) == "" {
		return nil
	}
	node, err := html.Parse(strings.NewReader(fragment))
	if err != nil {
		return nil
	}
	var out []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "h1" || n.Data == "h2" || n.Data == "h3") {
			out = append(out, nodeText(n))
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(node)
	return out
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max]) + "…"
}

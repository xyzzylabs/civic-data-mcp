package archives

import (
	"slices"
	"strings"

	"golang.org/x/net/html"
)

func htmlAttr(n *html.Node, k string) string {
	for _, a := range n.Attr {
		if a.Key == k && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}
func htmlClass(n *html.Node, c string) bool {
	return slices.Contains(strings.Fields(htmlAttr(n, "class")), c)
}
func htmlText(n *html.Node) string {
	var b strings.Builder
	for v := range n.Descendants() {
		if v.Type == html.TextNode && v.Parent.Data != "script" && v.Parent.Data != "style" {
			b.WriteString(v.Data)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

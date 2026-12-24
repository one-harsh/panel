package transport

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	surfacev1 "github.com/one-harsh/panel/protocol/surface/v1"
)

const MaxPages = 1000

func Pages(first *url.URL, visit func(page *url.URL) (http.Header, error)) error {
	asked := http.MethodGet + " " + first.Path
	next := first
	for page := 0; next != nil; page++ {
		if page == MaxPages {
			return &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: more than %d pages", asked, MaxPages)}
		}
		header, err := visit(next)
		if err != nil {
			return err
		}
		if next, err = nextPage(next, header); err != nil {
			return &surfacev1.CouldNotRead{Message: fmt.Sprintf("%s: the host named %s", asked, Bounded(err.Error()))}
		}
	}
	return nil
}

func nextPage(page *url.URL, header http.Header) (*url.URL, error) {
	for _, value := range header.Values("Link") {
		for _, link := range strings.Split(value, ",") {
			target, params, found := strings.Cut(strings.TrimSpace(link), ";")
			if !found || !strings.Contains(params, `rel="next"`) {
				continue
			}
			next, err := page.Parse(strings.Trim(strings.TrimSpace(target), "<>"))
			if err != nil {
				return nil, fmt.Errorf("a next page %q: %w", target, err)
			}
			// Every request carries the credential, so a page on another host is
			// refused.
			if !SameOrigin(next, page) {
				return nil, fmt.Errorf("a next page on %s, not on %s", next.Host, page.Host)
			}
			return next, nil
		}
	}
	return nil, nil
}

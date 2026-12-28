package azure

import (
	"fmt"
	"net/url"
	"strings"
)

// maxPages bounds a paged listing, so a service that keeps returning a next
// link cannot loop forever.
const maxPages = 1000

// pager follows the nextLink of a paged ARM response. Every link is sent with
// the ARM token, so it must stay on the endpoint's host, over https; a link
// seen before or a listing past maxPages stops the listing with an error.
type pager struct {
	host  string
	seen  map[string]bool
	pages int
}

func newPager(endpoint string) (*pager, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid ARM endpoint %q: %w", endpoint, err)
	}
	return &pager{host: strings.ToLower(u.Host), seen: map[string]bool{}}, nil
}

// next checks the link of the next page; "" ends the listing.
func (p *pager) next(link string) error {
	if link == "" {
		return nil
	}
	u, err := url.Parse(link)
	if err != nil {
		return fmt.Errorf("invalid next page link: %w", err)
	}
	if u.Scheme != "https" || !strings.EqualFold(u.Host, p.host) || u.User != nil {
		return fmt.Errorf("refusing the next page link to %s://%s: not the ARM endpoint %s", u.Scheme, u.Host, p.host)
	}
	if p.seen[link] {
		return fmt.Errorf("the listing returned the same next page link twice")
	}
	p.seen[link] = true
	if p.pages++; p.pages > maxPages {
		return fmt.Errorf("the listing has more than %d pages", maxPages)
	}
	return nil
}

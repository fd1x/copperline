// Package lcsc looks up a part's manufacturer part number (MPN) by its LCSC
// code, and tells LCSC codes from Seeed SKUs.
package lcsc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// DefaultURL is the host LCSC's own product pages read part details from.
const DefaultURL = "https://wmsc.lcsc.com"

var (
	code = regexp.MustCompile(`^C\d+$`)
	sku  = regexp.MustCompile(`^\d+$`)
)

// IsCode tells whether s is an LCSC part number (C and digits).
func IsCode(s string) bool { return code.MatchString(s) }

// IsSeeedSKU tells whether s is a Seeed SKU (digits only), which Seeed's
// assembly service takes in place of an MPN.
func IsSeeedSKU(s string) bool { return sku.MatchString(s) }

// Link is the part's product page.
func Link(code string) string {
	switch {
	case IsCode(code):
		return "https://www.lcsc.com/product-detail/" + code + ".html"
	case IsSeeedSKU(code):
		return "https://www.seeedstudio.com/"
	}
	return ""
}

// Product is what LCSC knows of a part.
type Product struct {
	Code  string
	MPN   string
	Maker string
}

// Client asks LCSC one part at a time, Delay apart.
type Client struct {
	HTTP      *http.Client
	BaseURL   string
	UserAgent string
	Delay     time.Duration

	mu   sync.Mutex
	last time.Time
}

// ErrNotFound is a code LCSC does not know.
var ErrNotFound = errors.New("not found at LCSC")

type reply struct {
	Code   int    `json:"code"`
	Msg    string `json:"msg"`
	Result *struct {
		ProductCode  string `json:"productCode"`
		ProductModel string `json:"productModel"`
		BrandNameEn  string `json:"brandNameEn"`
	} `json:"result"`
}

// Product looks up one LCSC code.
func (c *Client) Product(ctx context.Context, lcsc string) (Product, error) {
	if !IsCode(lcsc) {
		return Product{}, fmt.Errorf("%q is not an LCSC part number (C and digits)", lcsc)
	}
	if err := c.wait(ctx); err != nil {
		return Product{}, err
	}
	u := strings.TrimRight(c.BaseURL, "/") + "/ftps/wm/product/detail?productCode=" + url.QueryEscape(lcsc)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return Product{}, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Product{}, fmt.Errorf("%s: %w", lcsc, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Product{}, fmt.Errorf("%s: LCSC answered %s", lcsc, resp.Status)
	}
	var r reply
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&r); err != nil {
		return Product{}, fmt.Errorf("%s: LCSC's answer: %w", lcsc, err)
	}
	if r.Code != http.StatusOK {
		return Product{}, fmt.Errorf("%s: LCSC answered code %d %s", lcsc, r.Code, r.Msg)
	}
	if r.Result == nil || r.Result.ProductModel == "" {
		return Product{}, fmt.Errorf("%s: %w", lcsc, ErrNotFound)
	}
	return Product{Code: lcsc, MPN: strings.TrimSpace(r.Result.ProductModel), Maker: strings.TrimSpace(r.Result.BrandNameEn)}, nil
}

func (c *Client) wait(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if d := time.Until(c.last.Add(c.Delay)); !c.last.IsZero() && d > 0 {
		t := time.NewTimer(d)
		select {
		case <-ctx.Done():
			t.Stop()
			return ctx.Err()
		case <-t.C:
		}
	}
	c.last = time.Now()
	return nil
}

package lcsc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func server(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return &Client{HTTP: s.Client(), BaseURL: s.URL, UserAgent: "copperline/test"}
}

func TestProductReadsTheModelAndMaker(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/ftps/wm/product/detail", r.URL.Path)
		assert.Equal(t, "C25744", r.URL.Query().Get("productCode"))
		assert.Equal(t, "copperline/test", r.UserAgent())
		_, _ = w.Write([]byte(`{"code":200,"msg":null,"result":{"productCode":"C25744","productModel":"0402WGF1002TCE","brandNameEn":"UNI-ROYAL"},"ok":true}`))
	})
	p, err := c.Product(context.Background(), "C25744")
	require.NoError(t, err)
	assert.Equal(t, Product{Code: "C25744", MPN: "0402WGF1002TCE", Maker: "UNI-ROYAL"}, p)
}

func TestProductFailsOnAnUnknownCodeOrABadAnswer(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("productCode") {
		case "C1":
			_, _ = w.Write([]byte(`{"code":200,"msg":null,"result":null,"ok":true}`))
		case "C2":
			http.Error(w, "slow down", http.StatusTooManyRequests)
		default:
			_, _ = w.Write([]byte(`<html>`))
		}
	})
	_, err := c.Product(context.Background(), "C1")
	require.ErrorIs(t, err, ErrNotFound)
	_, err = c.Product(context.Background(), "C2")
	require.ErrorContains(t, err, "429")
	_, err = c.Product(context.Background(), "C3")
	require.ErrorContains(t, err, "LCSC's answer")
	_, err = c.Product(context.Background(), "102010671")
	require.ErrorContains(t, err, "not an LCSC part number")
}

func TestProductWaitsBetweenCalls(t *testing.T) {
	c := server(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":200,"result":{"productModel":"X"}}`))
	})
	c.Delay = 50 * time.Millisecond
	start := time.Now()
	for range 3 {
		_, err := c.Product(context.Background(), "C1")
		require.NoError(t, err)
	}
	assert.GreaterOrEqual(t, time.Since(start), 100*time.Millisecond)
}

func TestCodesAndLinks(t *testing.T) {
	assert.True(t, IsCode("C25744"))
	assert.False(t, IsCode("102010671"))
	assert.True(t, IsSeeedSKU("102010671"))
	assert.False(t, IsSeeedSKU("C1"))
	assert.Equal(t, "https://www.lcsc.com/product-detail/C25744.html", Link("C25744"))
	assert.Equal(t, "https://www.seeedstudio.com/", Link("102010671"))
	assert.Empty(t, Link(""))
}

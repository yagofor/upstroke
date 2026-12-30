package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/yagofor/upstroke/internal/brand"
	"github.com/yagofor/upstroke/internal/diag"
)

// sendReport sends exactly the report that the page showed. It needs the
// user's standing consent in the settings and a press of the button.
func (a *API) sendReport(ctx context.Context, r diag.Report) (any, error) {
	if brand.DiagnosticsURL == "" {
		return nil, errors.New("reports are not available in this version")
	}
	if !a.Settings.Get().Diagnostics {
		return nil, errParams
	}
	b, err := json.Marshal(r)
	if err != nil || len(b) > 1<<20 {
		return nil, errParams
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, brand.DiagnosticsURL, bytes.NewReader(b))
	if err != nil || req.URL.Scheme != "https" {
		return nil, errParams
	}
	req.Header.Set("Content-Type", "application/json")
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	res.Body.Close()
	if res.StatusCode >= 300 {
		return nil, errors.New(res.Status)
	}
	return nil, nil
}

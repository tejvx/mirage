package mirage

import (
	"context"
	"encoding/json"

	"mirage/internal/dom"
	"mirage/internal/engine"
	"mirage/internal/har"
	"mirage/internal/profiles"
)

type Options struct {
	RestrictPrivateNet bool
	MaxTabs            int
}

type Client struct {
	mgr *engine.Manager
}

type Tab = engine.Tab
type TabSnapshot = engine.TabSnapshot
type NavigateOptions = engine.NavigateOptions
type FetchOptions = engine.FetchOptions
type DiffRow = engine.DiffRow
type SavedState = engine.SavedTabState
type SelectorMatch = dom.SelectorMatch

func New(opts ...Options) *Client {
	var cfg engine.ManagerConfig
	if len(opts) > 0 {
		cfg.RestrictPrivateNet = opts[0].RestrictPrivateNet
		cfg.MaxTabs = opts[0].MaxTabs
	}
	return &Client{mgr: engine.NewManager(cfg)}
}

func ListPersonas() []profiles.ProfileSummary {
	return profiles.Summaries()
}

func (c *Client) NewTab(personaID string, proxyURL ...string) (*Tab, error) {
	px := ""
	if len(proxyURL) > 0 {
		px = proxyURL[0]
	}
	return c.mgr.CreateTab(personaID, px)
}

func (c *Client) Fetch(ctx context.Context, personaID, targetURL string) (*TabSnapshot, error) {
	t, err := c.mgr.CreateTab(personaID, "")
	if err != nil {
		return nil, err
	}
	defer c.mgr.DeleteTab(t.ID)
	return t.Navigate(ctx, targetURL, NavigateOptions{})
}

func (c *Client) Diff(ctx context.Context, targetURL string, personas ...string) []DiffRow {
	return c.mgr.DiffPersonas(ctx, targetURL, personas)
}

func MarshalHAR(h har.Archive) ([]byte, error) {
	return json.MarshalIndent(h, "", "  ")
}

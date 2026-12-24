package browser

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chromedp/cdproto/domstorage"
	"github.com/chromedp/cdproto/storage"
	"github.com/chromedp/chromedp"

	"github.com/bezmoradi/proctor/protocol"
	"github.com/bezmoradi/proctor/protocol/plural"
)

const (
	storageBytes = 8 << 20
	maxCookies   = 1000
)

func (d *Driver) storage(ctx context.Context, p protocol.CallParams) (protocol.CallResult, error) {
	t, err := d.lookup(p.Handle)
	if err != nil {
		return protocol.CallResult{}, err
	}
	what := fmt.Sprintf("storage on %s", p.Handle)
	start := time.Now()
	cctx, cancel := within(ctx, t.ctx)
	defer cancel()
	origin, err := retryEval[string](cctx, `location.origin`)
	if err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	local, session := map[string]any{}, map[string]any{}
	size := 0
	if origin != "" && origin != "null" {
		for _, part := range []struct {
			local bool
			into  map[string]any
		}{{true, local}, {false, session}} {
			items, err := chromedp.Call(cctx, domstorage.GetDOMStorageItems, domstorage.GetDOMStorageItemsParams{StorageID: &domstorage.StorageID{SecurityOrigin: origin, IsLocalStorage: part.local}})
			if err != nil {
				return protocol.CallResult{}, failed(cctx, what, err)
			}
			for _, kv := range items.Entries {
				if len(kv) != 2 {
					continue
				}
				size += len(kv[0]) + len(kv[1])
				part.into[t.scrub(kv[0])] = t.scrub(kv[1])
			}
		}
	}
	if size > storageBytes {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the page's local and session storage hold %d bytes; the browser driver reads at most %d", what, size, storageBytes)
	}
	got, err := chromedp.CallBrowser(cctx, storage.GetCookies, storage.GetCookiesParams{BrowserContextID: chromedp.FromContext(t.ctx).BrowserContextID})
	if err != nil {
		return protocol.CallResult{}, failed(cctx, what, err)
	}
	if len(got.Cookies) > maxCookies {
		return protocol.CallResult{}, protocol.Errorf(protocol.CauseUnreadableResponse, "%s: the handle holds %d cookies; the browser driver reads at most %d", what, len(got.Cookies), maxCookies)
	}
	sort.SliceStable(got.Cookies, func(i, j int) bool {
		a, b := got.Cookies[i], got.Cookies[j]
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Name < b.Name
	})
	cookies := make([]any, 0, len(got.Cookies))
	var sb strings.Builder
	for _, c := range got.Cookies {
		e := map[string]any{
			"name":        c.Name,
			"domain":      c.Domain,
			"path":        c.Path,
			"secure":      c.Secure,
			"http_only":   c.HTTPOnly,
			"session":     c.Session,
			"partitioned": c.PartitionKey != nil,
		}
		if c.SameSite != "" {
			e["same_site"] = string(c.SameSite)
		}
		if !c.Session && c.Expires > 0 && !math.IsInf(c.Expires, 0) && c.Expires < 253402300800 {
			e["expires"] = time.Unix(int64(c.Expires), 0).UTC().Format(time.RFC3339)
		}
		cookies = append(cookies, e)
		fmt.Fprintf(&sb, "cookie %s for %s%s: secure %t, http_only %t, same_site %v\n", c.Name, c.Domain, c.Path, c.Secure, c.HTTPOnly, e["same_site"])
	}
	for _, part := range []struct {
		name string
		m    map[string]any
	}{{"local_storage", local}, {"session_storage", session}} {
		keys := slices.Sorted(maps.Keys(part.m))
		fmt.Fprintf(&sb, "%s: %s", part.name, plural.Count(len(keys), "key"))
		if len(keys) > 0 {
			shown := keys
			if len(shown) > 20 {
				shown = shown[:20]
			}
			fmt.Fprintf(&sb, " (%s)", strings.Join(shown, ", "))
		}
		sb.WriteString("\n")
	}
	return protocol.CallResult{
		Fact: map[string]any{
			"origin":          t.scrub(origin),
			"local_storage":   local,
			"session_storage": session,
			"cookies":         cookies,
		},
		Evidence: protocol.Evidence{
			Summary:         fmt.Sprintf("%s: %s, %s, %s, %s", what, origin, plural.Count(len(local), "local storage key"), plural.Count(len(session), "session storage key"), plural.Count(len(cookies), "cookie")),
			ResponseExcerpt: excerpt(sb.String()),
			DurationMS:      time.Since(start).Milliseconds(),
		},
	}, nil
}

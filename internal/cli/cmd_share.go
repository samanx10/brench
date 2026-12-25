package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/samanx10/brench/internal/flagx"
	share "github.com/samanx10/brench/internal/render"
)

const shareHelp = `Usage:
  brench share <result.json> --server URL [flags]
  brench share --delete URL --delete-token TOKEN [--server URL]
  brench share --list --server URL --admin-token T
  brench share --admin-delete URL|ID --admin-token T [--server URL]

Uploads a saved result (brench run/vs/llm --json) to a brench share server
(brench share-server, which you run yourself) and prints the link and a
delete token. Nothing is uploaded unless a server is given with --server or
BRENCH_SHARE_SERVER. Before upload the result is redacted again: auth and
other secret-looking headers, request bodies, credentials and secret-looking
query values in URLs, and agent error strings. The server redacts once more.

Flags:
      --server URL        share server, e.g. https://bench.example.com
                          (default $BRENCH_SHARE_SERVER)
      --token T           upload token, if the server requires one
                          (default $BRENCH_SHARE_TOKEN)
      --expires D         ask the server to delete the report after D
                          (e.g. 7d, 24h); the server caps it at its --max-age
      --dry-run           print exactly what would be uploaded and exit
      --delete URL        delete a shared report (its link or id)
      --delete-token T    the delete token printed at upload

Admin (needs the server's --admin-token):
      --admin-token T     admin token (default $BRENCH_SHARE_ADMIN_TOKEN)
      --list              list stored reports: id, kind, created, size, expiry
      --admin-delete REF  delete any report by link or id

The same upload runs after a benchmark with --share URL on run, vs and llm.

Examples:
  brench share run.json --dry-run
  brench share run.json --server https://bench.example.com
  BRENCH_SHARE_SERVER=https://bench.example.com brench share vs.json
  brench run https://api.example.com -d 30s --share https://bench.example.com
`

type shareOptions struct {
	input, server, token, deleteRef, deleteToken string
	expires, adminToken, adminDelete             string
	dryRun, list                                 bool
}

func (a *App) shareCmd(args []string) int {
	var o shareOptions
	fs := flag.NewFlagSet("share", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	fs.StringVar(&o.server, "server", "", "")
	fs.StringVar(&o.token, "token", "", "")
	fs.StringVar(&o.deleteRef, "delete", "", "")
	fs.StringVar(&o.deleteToken, "delete-token", "", "")
	fs.BoolVar(&o.dryRun, "dry-run", false, "")
	fs.StringVar(&o.expires, "expires", "", "")
	fs.StringVar(&o.adminToken, "admin-token", "", "")
	fs.StringVar(&o.adminDelete, "admin-delete", "", "")
	fs.BoolVar(&o.list, "list", false, "")
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				fmt.Fprint(a.stdout, shareHelp)
				return ExitOK
			}
			return a.usageFail("share", flagx.Explain(err, fs))
		}
		rest := fs.Args()
		if len(rest) == 0 {
			break
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
	if o.server == "" {
		o.server = a.getenv("BRENCH_SHARE_SERVER")
	}
	if o.token == "" {
		o.token = a.getenv("BRENCH_SHARE_TOKEN")
	}
	if o.adminToken == "" {
		o.adminToken = a.getenv("BRENCH_SHARE_ADMIN_TOKEN")
	}
	if o.list || o.adminDelete != "" {
		if len(positional) > 0 || (o.list && o.adminDelete != "") || o.deleteRef != "" {
			return a.usageFail("share", errors.New("--list and --admin-delete take no input file and go alone"))
		}
		if o.adminToken == "" {
			return a.usageFail("share", errors.New("--list and --admin-delete need --admin-token (or BRENCH_SHARE_ADMIN_TOKEN)"))
		}
		if o.list {
			return a.shareList(o)
		}
		return a.shareAdminDelete(o)
	}
	if o.expires != "" {
		if _, err := parseShareDuration(o.expires); err != nil {
			return a.usageFail("share", fmt.Errorf("--expires: %v", err))
		}
	}
	if o.deleteRef != "" {
		if len(positional) > 0 {
			return a.usageFail("share", errors.New("--delete takes no input file"))
		}
		return a.shareDelete(o)
	}
	if len(positional) != 1 {
		return a.usageFail("share", errors.New("expected one input file: brench share result.json --server URL"))
	}
	o.input = positional[0]

	var data []byte
	var err error
	if o.input == "-" {
		data, err = io.ReadAll(io.LimitReader(a.stdin, 256<<20))
	} else {
		data, err = os.ReadFile(o.input)
	}
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", readErr(o.input, "input", err))
		return ExitUsage
	}
	doc, err := share.Decode(data)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %s: %v\n", o.input, err)
		return ExitUsage
	}
	if o.dryRun {
		body, err := shareBody(doc)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench: %v\n", err)
			return ExitRunFailed
		}
		if o.server == "" {
			fmt.Fprintf(a.stderr, "dry run: %d bytes (%s, redacted) would be uploaded; no server is set (pass --server URL or set BRENCH_SHARE_SERVER)\n", len(body), doc.Kind)
		} else {
			fmt.Fprintf(a.stderr, "dry run: would POST %d bytes (%s, redacted) to %s/api/share\n", len(body), doc.Kind, strings.TrimRight(o.server, "/"))
		}
		fmt.Fprintln(a.stderr, "nothing was uploaded; the exact body follows on stdout")
		_, _ = a.stdout.Write(body)
		return ExitOK
	}
	if o.server == "" {
		return a.usageFail("share", errors.New("no share server: pass --server URL or set BRENCH_SHARE_SERVER (nothing is uploaded without one)"))
	}
	return a.uploadShare(a.stdout, o.server, o.token, o.expires, doc)
}

func (a *App) usageFail(cmd string, err error) int {
	fmt.Fprintf(a.stderr, "brench: %v\nRun 'brench help %s' for usage.\n", err, cmd)
	return ExitUsage
}

// shareBody is the redacted JSON that an upload sends.
func shareBody(d share.Doc) ([]byte, error) {
	var b bytes.Buffer
	if err := writeJSONDoc(&b, scrubDoc(d)); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// shareResponse is what POST /api/share returns.
type shareResponse struct {
	ID          string `json:"id"`
	URL         string `json:"url"`
	DeleteToken string `json:"deleteToken"`
	ExpiresAt   string `json:"expiresAt,omitempty"`
	Error       string `json:"error,omitempty"`
}

var shareClient = &http.Client{Timeout: 30 * time.Second}

// uploadShare posts d to server and prints the link. It backs `brench share`
// and --share URL on run, vs and llm.
func (a *App) uploadShare(out io.Writer, server, token, expires string, d share.Doc) int {
	base, err := checkBaseURL("share server", server)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: %v\n", err)
		return ExitUsage
	}
	body, err := shareBody(d)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: share: %v\n", err)
		return ExitRunFailed
	}
	endpoint := base + "/api/share"
	if expires != "" {
		endpoint += "?expires=" + url.QueryEscape(expires)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: share: %v\n", err)
		return ExitRunFailed
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "brench/"+a.build.Version)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := shareClient.Do(req)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: share: upload to %s failed: %v\n", base, err)
		return ExitRunFailed
	}
	defer resp.Body.Close()
	var sr shareResponse
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&sr)
	if resp.StatusCode != http.StatusCreated {
		msg := sr.Error
		if msg == "" {
			msg = resp.Status
		}
		fmt.Fprintf(a.stderr, "brench: share: %s refused the upload: %s\n", base, msg)
		return ExitRunFailed
	}
	fmt.Fprintf(out, "shared: %s\n", sr.URL)
	if sr.ExpiresAt != "" {
		fmt.Fprintf(out, "expires: %s (the server deletes it then)\n", sr.ExpiresAt)
	}
	fmt.Fprintf(out, "delete token (keep it; it is shown once): %s\n", sr.DeleteToken)
	fmt.Fprintf(out, "delete with: brench share --delete %s --delete-token %s\n", sr.URL, sr.DeleteToken)
	return ExitOK
}

// shareRef splits a share link (or an id plus --server) into base and id.
func shareRef(ref, server, flagName string) (base, id string, err error) {
	ref = strings.TrimRight(ref, "/")
	if i := strings.LastIndex(ref, "/r/"); i >= 0 && strings.Contains(ref, "://") {
		base, id = ref[:i], ref[i+3:]
	} else {
		if server == "" {
			return "", "", usagef("%s with an id needs --server URL (or pass the full link)", flagName)
		}
		base, id = server, ref
	}
	base, err = checkBaseURL("share server", base)
	if err != nil {
		return "", "", err
	}
	if !validShareID(id) {
		return "", "", usagef("not a share id: %q", id)
	}
	return base, id, nil
}

// shareDelete deletes a shared report by link or id.
func (a *App) shareDelete(o shareOptions) int {
	if o.deleteToken == "" {
		return a.usageFail("share", errors.New("--delete needs --delete-token (printed at upload)"))
	}
	base, id, err := shareRef(o.deleteRef, o.server, "--delete")
	if err != nil {
		return a.usageFail("share", err)
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodDelete, base+"/api/share/"+id, nil)
	req.Header.Set(deleteTokenHeader, o.deleteToken)
	resp, err := shareClient.Do(req)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: share: delete failed: %v\n", err)
		return ExitRunFailed
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		fmt.Fprintf(a.stderr, "brench: share: delete refused: %s\n", resp.Status)
		return ExitRunFailed
	}
	fmt.Fprintf(a.stdout, "deleted %s/r/%s\n", base, id)
	return ExitOK
}

// shareAfterRun uploads a finished result for --share URL; it returns the
// exit code to merge (ExitOK on success).
func (a *App) shareAfterRun(server string, d share.Doc) int {
	if server == "" {
		return ExitOK
	}
	return a.uploadShare(a.stderr, server, a.getenv("BRENCH_SHARE_TOKEN"), "", d)
}

// shareList prints every report on the server, following the pages.
func (a *App) shareList(o shareOptions) int {
	if o.server == "" {
		return a.usageFail("share", errors.New("--list needs --server URL (or BRENCH_SHARE_SERVER)"))
	}
	base, err := checkBaseURL("share server", o.server)
	if err != nil {
		return a.usageFail("share", err)
	}
	var rows []adminReport
	var total int
	var totalBytes int64
	cursor := ""
	for page := 0; page < 10000; page++ {
		u := base + "/api/admin/reports?limit=500"
		if cursor != "" {
			u += "&cursor=" + url.QueryEscape(cursor)
		}
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, u, nil)
		req.Header.Set("Authorization", "Bearer "+o.adminToken)
		resp, err := shareClient.Do(req)
		if err != nil {
			fmt.Fprintf(a.stderr, "brench: share: list failed: %v\n", err)
			return ExitRunFailed
		}
		var l adminList
		var e shareResponse
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			_ = json.Unmarshal(body, &e)
			msg := e.Error
			if msg == "" {
				msg = resp.Status
			}
			if resp.StatusCode == http.StatusNotFound {
				msg += " (is the server started with --admin-token?)"
			}
			fmt.Fprintf(a.stderr, "brench: share: list refused: %s\n", msg)
			return ExitRunFailed
		}
		if err := json.Unmarshal(body, &l); err != nil {
			fmt.Fprintf(a.stderr, "brench: share: bad list response: %v\n", err)
			return ExitRunFailed
		}
		rows = append(rows, l.Reports...)
		total, totalBytes = l.Total, l.TotalBytes
		if l.Next == "" {
			break
		}
		cursor = l.Next
	}
	fmt.Fprintf(a.stdout, "%-22s  %-10s  %-20s  %10s  %-20s\n", "ID", "KIND", "CREATED", "SIZE", "EXPIRES")
	for _, r := range rows {
		exp := r.Expires
		if exp == "" {
			exp = "never"
		}
		fmt.Fprintf(a.stdout, "%-22s  %-10s  %-20s  %10d  %-20s\n", r.ID, r.Kind, r.Created, r.Size, exp)
	}
	fmt.Fprintf(a.stdout, "%d reports, %d bytes\n", total, totalBytes)
	return ExitOK
}

// shareAdminDelete deletes any report with the admin token.
func (a *App) shareAdminDelete(o shareOptions) int {
	base, id, err := shareRef(o.adminDelete, o.server, "--admin-delete")
	if err != nil {
		return a.usageFail("share", err)
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodDelete, base+"/api/admin/reports/"+id, nil)
	req.Header.Set("Authorization", "Bearer "+o.adminToken)
	resp, err := shareClient.Do(req)
	if err != nil {
		fmt.Fprintf(a.stderr, "brench: share: delete failed: %v\n", err)
		return ExitRunFailed
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		fmt.Fprintf(a.stderr, "brench: share: delete refused: %s\n", resp.Status)
		return ExitRunFailed
	}
	fmt.Fprintf(a.stdout, "deleted %s/r/%s\n", base, id)
	return ExitOK
}

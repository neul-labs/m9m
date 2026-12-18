package productivity

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

const (
	airtableBaseURLEnv     = "M9M_AIRTABLE_BASE_URL"
	airtableDefaultBaseURL = "https://api.airtable.com"
	airtableNodeName       = "Airtable"
)

var (
	airtableBaseURLPattern  = regexp.MustCompile(`airtable\.com/([a-zA-Z0-9]{2,})`)
	airtableTableURLPattern = regexp.MustCompile(`airtable\.com/[a-zA-Z0-9]{2,}/([a-zA-Z0-9]{2,})`)
	airtableOAuthPattern    = regexp.MustCompile(`access_token:([^\s\]]+)`)
)

// AirtableNode implements n8n-nodes-base.airtable (typeVersion 2, 2.1).
// Records are output flattened as n8n does: {id, createdTime, ...fields}.
type AirtableNode struct {
	*base.BaseNode
	httpClient *http.Client
}

// NewAirtableNode creates an Airtable node.
func NewAirtableNode() *AirtableNode {
	return &AirtableNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        airtableNodeName,
			Description: "Create, search, update, upsert and delete Airtable records",
			Category:    "productivity",
		}),
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
}

// Execute runs the node once per input item.
func (n *AirtableNode) Execute(items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), items, params)
}

// ExecuteWithContext runs the node once per input item.
func (n *AirtableNode) ExecuteWithContext(ctx context.Context, items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	token := ""
	cred := base.Credential(params, "airtableTokenApi", "airtableApi", "airtableOAuth2Api")
	if cred != nil {
		token = cred["accessToken"]
		if token == "" {
			token = cred["apiKey"]
		}
		if token == "" {
			token = oauthAccessToken(cred["oauthTokenData"])
		}
	}
	if token == "" {
		return nil, fmt.Errorf("airtable: an airtableTokenApi (accessToken) or airtableApi (apiKey) credential is required")
	}
	c := &airtableClient{
		http:    n.httpClient,
		baseURL: base.ServiceBaseURL(cred, airtableBaseURLEnv, airtableDefaultBaseURL) + "/v0",
		token:   token,
		ctx:     ctx,
	}
	if len(items) == 0 {
		items = []model.DataItem{{JSON: map[string]interface{}{}}}
	}
	var out []model.DataItem
	for i := range items {
		p, err := base.ResolveItemParams(params, airtableNodeName, items, i)
		if err != nil {
			return nil, fmt.Errorf("airtable: item %d: %w", i, err)
		}
		res, err := c.item(p, items[i])
		if err != nil {
			return nil, fmt.Errorf("airtable: item %d: %w", i, err)
		}
		for j := range res {
			res[j].PairedItem = map[string]interface{}{"item": i}
		}
		out = append(out, res...)
	}
	return out, nil
}

func oauthAccessToken(raw string) string {
	if raw == "" {
		return ""
	}
	var data map[string]interface{}
	if json.Unmarshal([]byte(raw), &data) == nil {
		if t, ok := data["access_token"].(string); ok {
			return t
		}
	}
	if m := airtableOAuthPattern.FindStringSubmatch(raw); m != nil {
		return m[1]
	}
	return ""
}

func atStr(v interface{}) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func atBool(v interface{}, def bool) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		if b, err := strconv.ParseBool(t); err == nil {
			return b
		}
	}
	return def
}

func atInt(v interface{}, def int) int {
	switch t := v.(type) {
	case float64:
		return int(t)
	case int:
		return t
	case int64:
		return int(t)
	case string:
		if n, err := strconv.Atoi(t); err == nil {
			return n
		}
	}
	return def
}

func atMap(v interface{}) map[string]interface{} {
	if m, ok := v.(map[string]interface{}); ok {
		return m
	}
	return map[string]interface{}{}
}

func atList(v interface{}) []string {
	var out []string
	switch t := v.(type) {
	case []interface{}:
		for _, e := range t {
			if s := strings.TrimSpace(atStr(e)); s != "" {
				out = append(out, s)
			}
		}
	case string:
		for _, s := range strings.Split(t, ",") {
			if s = strings.TrimSpace(s); s != "" {
				out = append(out, s)
			}
		}
	}
	return out
}

// rlValue reads an n8n resource locator ({"__rl": true, "value", "mode"})
// or a plain value; for mode "url" the id is taken from the URL.
func rlValue(v interface{}, urlPattern *regexp.Regexp) string {
	m, ok := v.(map[string]interface{})
	if !ok {
		return atStr(v)
	}
	val := atStr(m["value"])
	if atStr(m["mode"]) == "url" && urlPattern != nil {
		if sub := urlPattern.FindStringSubmatch(val); sub != nil {
			return sub[1]
		}
	}
	return val
}

// flattenRecord is n8n's flattenOutput: {id, createdTime, ...fields}.
func flattenRecord(record map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range record {
		if k != "fields" {
			out[k] = v
		}
	}
	for k, v := range atMap(record["fields"]) {
		out[k] = v
	}
	return out
}

type airtableClient struct {
	http    *http.Client
	baseURL string
	token   string
	ctx     context.Context
}

func (c *airtableClient) request(method, path string, qs url.Values, body interface{}) (map[string]interface{}, error) {
	u := c.baseURL + path
	if len(qs) > 0 {
		u += "?" + qs.Encode()
	}
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(c.ctx, method, u, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("airtable returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	out := map[string]interface{}{}
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, fmt.Errorf("decode response: %w", err)
		}
	}
	return out, nil
}

// listAll pages through a list endpoint (GET with ?offset= or POST
// listRecords with body.offset) and returns up to max elements of key
// (all of them when max is 0).
func (c *airtableClient) listAll(method, path string, body map[string]interface{}, key string, max int) ([]interface{}, error) {
	qs := url.Values{}
	var all []interface{}
	for {
		var (
			res map[string]interface{}
			err error
		)
		if method == http.MethodGet {
			res, err = c.request(method, path, qs, nil)
		} else {
			res, err = c.request(method, path, nil, body)
		}
		if err != nil {
			return nil, err
		}
		list, _ := res[key].([]interface{})
		all = append(all, list...)
		offset := atStr(res["offset"])
		if offset == "" || (max > 0 && len(all) >= max) {
			break
		}
		if method == http.MethodGet {
			qs.Set("offset", offset)
		} else {
			body["offset"] = offset
		}
	}
	if max > 0 && len(all) > max {
		all = all[:max]
	}
	return all, nil
}

func recordItems(records []interface{}) []model.DataItem {
	out := make([]model.DataItem, 0, len(records))
	for _, r := range records {
		out = append(out, model.DataItem{JSON: flattenRecord(atMap(r))})
	}
	return out
}

func listItems(list []interface{}) []model.DataItem {
	out := make([]model.DataItem, 0, len(list))
	for _, e := range list {
		out = append(out, model.DataItem{JSON: atMap(e)})
	}
	return out
}

func (c *airtableClient) item(p map[string]interface{}, item model.DataItem) ([]model.DataItem, error) {
	resource := atStr(p["resource"])
	if resource == "" {
		resource = "record"
	}
	op := atStr(p["operation"])
	baseID := rlValue(p["base"], airtableBaseURLPattern)

	if resource == "base" {
		switch op {
		case "getMany", "":
			max := 0
			if !atBool(p["returnAll"], true) {
				max = atInt(p["limit"], 100)
			}
			bases, err := c.listAll(http.MethodGet, "/meta/bases", nil, "bases", max)
			if err != nil {
				return nil, err
			}
			return listItems(bases), nil
		case "getSchema":
			res, err := c.request(http.MethodGet, "/meta/bases/"+url.PathEscape(baseID)+"/tables", nil, nil)
			if err != nil {
				return nil, err
			}
			tables, _ := res["tables"].([]interface{})
			return listItems(tables), nil
		}
		return nil, fmt.Errorf("unsupported base operation %q", op)
	}
	if resource != "record" {
		return nil, fmt.Errorf("unsupported resource %q", resource)
	}

	table := rlValue(p["table"], airtableTableURLPattern)
	if baseID == "" || table == "" {
		return nil, fmt.Errorf("base and table are required")
	}
	endpoint := "/" + url.PathEscape(baseID) + "/" + url.PathEscape(table)
	opts := atMap(p["options"])
	typecast := atBool(opts["typecast"], false)

	switch op {
	case "create":
		fields := recordFields(p, item, opts)
		res, err := c.request(http.MethodPost, endpoint, nil, map[string]interface{}{"typecast": typecast, "fields": fields})
		if err != nil {
			return nil, err
		}
		return []model.DataItem{{JSON: flattenRecord(res)}}, nil

	case "get":
		res, err := c.request(http.MethodGet, endpoint+"/"+url.PathEscape(atStr(p["id"])), nil, nil)
		if err != nil {
			return nil, err
		}
		return []model.DataItem{{JSON: flattenRecord(res)}}, nil

	case "deleteRecord":
		res, err := c.request(http.MethodDelete, endpoint+"/"+url.PathEscape(atStr(p["id"])), nil, nil)
		if err != nil {
			return nil, err
		}
		return []model.DataItem{{JSON: res}}, nil

	case "search":
		body := map[string]interface{}{}
		if f := atStr(p["filterByFormula"]); f != "" {
			body["filterByFormula"] = f
		}
		if fields := atList(opts["fields"]); len(fields) > 0 {
			body["fields"] = fields
		}
		if view := rlValue(opts["view"], nil); view != "" {
			body["view"] = view
		}
		if sorts := sortList(p["sort"]); len(sorts) > 0 {
			body["sort"] = sorts
		}
		var records []interface{}
		if atBool(p["returnAll"], true) {
			var err error
			records, err = c.listAll(http.MethodPost, endpoint+"/listRecords", body, "records", 0)
			if err != nil {
				return nil, err
			}
		} else {
			body["maxRecords"] = atInt(p["limit"], 100)
			res, err := c.request(http.MethodPost, endpoint+"/listRecords", nil, body)
			if err != nil {
				return nil, err
			}
			records, _ = res["records"].([]interface{})
		}
		return recordItems(records), nil

	case "update":
		return c.update(endpoint, p, item, opts, typecast)

	case "upsert":
		return c.upsert(endpoint, p, item, opts, typecast)
	}
	return nil, fmt.Errorf("unsupported record operation %q", op)
}

// recordFields reads the resourceMapper "columns" parameter: defineBelow
// takes columns.value, autoMapInputData takes the input item's JSON. Both
// drop options.ignoreFields.
func recordFields(p map[string]interface{}, item model.DataItem, opts map[string]interface{}) map[string]interface{} {
	columns := atMap(p["columns"])
	src := atMap(columns["value"])
	if atStr(columns["mappingMode"]) == "autoMapInputData" {
		src = item.JSON
	}
	fields := map[string]interface{}{}
	for k, v := range src {
		fields[k] = v
	}
	for _, f := range atList(opts["ignoreFields"]) {
		delete(fields, f)
	}
	return fields
}

// sortList reads n8n's sort fixedCollection {property: [{field, direction}]}.
func sortList(v interface{}) []interface{} {
	var out []interface{}
	props, _ := atMap(v)["property"].([]interface{})
	for _, s := range props {
		sm := atMap(s)
		entry := map[string]interface{}{"field": atStr(sm["field"])}
		if d := atStr(sm["direction"]); d != "" {
			entry["direction"] = d
		}
		out = append(out, entry)
	}
	return out
}

func matchingColumns(p map[string]interface{}) []string {
	match := atList(atMap(p["columns"])["matchingColumns"])
	if len(match) == 0 {
		match = []string{"id"}
	}
	return match
}

// update follows n8n's update operation: match on id, or else list the
// table and update the records whose matching columns equal the new values
// (the first only, unless options.updateAllMatches).
func (c *airtableClient) update(endpoint string, p map[string]interface{}, item model.DataItem, opts map[string]interface{}, typecast bool) ([]model.DataItem, error) {
	match := matchingColumns(p)
	fields := recordFields(p, item, opts)
	var records []interface{}
	if contains(match, "id") {
		id := atStr(fields["id"])
		if id == "" {
			return nil, fmt.Errorf("update needs an id to match on")
		}
		delete(fields, "id")
		records = append(records, map[string]interface{}{"id": id, "fields": fields})
	} else {
		existing, err := c.listAll(http.MethodGet, endpoint, nil, "records", 0)
		if err != nil {
			return nil, err
		}
		updateAll := atBool(opts["updateAllMatches"], false)
		for _, r := range existing {
			rm := atMap(r)
			if !fieldsMatch(atMap(rm["fields"]), fields, match) {
				continue
			}
			records = append(records, map[string]interface{}{"id": rm["id"], "fields": fields})
			if !updateAll {
				break
			}
		}
		if len(records) == 0 {
			return []model.DataItem{}, nil
		}
	}
	res, err := c.request(http.MethodPatch, endpoint, nil, map[string]interface{}{"typecast": typecast, "records": records})
	if err != nil {
		return nil, err
	}
	out, _ := res["records"].([]interface{})
	return recordItems(out), nil
}

// upsert updates the record matched on id, or creates/updates through
// Airtable's performUpsert with fieldsToMergeOn = the matching columns.
func (c *airtableClient) upsert(endpoint string, p map[string]interface{}, item model.DataItem, opts map[string]interface{}, typecast bool) ([]model.DataItem, error) {
	match := matchingColumns(p)
	fields := recordFields(p, item, opts)
	body := map[string]interface{}{"typecast": typecast}
	if contains(match, "id") {
		id := atStr(fields["id"])
		delete(fields, "id")
		if id == "" {
			res, err := c.request(http.MethodPost, endpoint, nil, map[string]interface{}{"typecast": typecast, "fields": fields})
			if err != nil {
				return nil, err
			}
			return []model.DataItem{{JSON: flattenRecord(res)}}, nil
		}
		body["records"] = []interface{}{map[string]interface{}{"id": id, "fields": fields}}
	} else {
		delete(fields, "id")
		body["performUpsert"] = map[string]interface{}{"fieldsToMergeOn": match}
		body["records"] = []interface{}{map[string]interface{}{"fields": fields}}
	}
	res, err := c.request(http.MethodPatch, endpoint, nil, body)
	if err != nil {
		return nil, err
	}
	records, _ := res["records"].([]interface{})
	return recordItems(records), nil
}

func fieldsMatch(have, want map[string]interface{}, cols []string) bool {
	for _, col := range cols {
		if !reflect.DeepEqual(have[col], want[col]) && fmt.Sprint(have[col]) != fmt.Sprint(want[col]) {
			return false
		}
	}
	return true
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

// ResolvesOwnExpressions tells the engine to pass raw parameters: the node
// resolves n8n expressions itself, once per input item.
func (n *AirtableNode) ResolvesOwnExpressions() bool { return true }

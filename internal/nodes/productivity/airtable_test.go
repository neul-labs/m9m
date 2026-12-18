package productivity

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

type atRequest struct {
	Method, Path, Query, Auth string
	Body                      map[string]interface{}
}

func airtableFake(t *testing.T, h func(r *http.Request, body map[string]interface{}) interface{}) (*[]atRequest, *httptest.Server) {
	var reqs []atRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		reqs = append(reqs, atRequest{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Get("Authorization"), body})
		_ = json.NewEncoder(w).Encode(h(r, body))
	}))
	t.Cleanup(srv.Close)
	return &reqs, srv
}

func atParams(srvURL string, extra map[string]interface{}) map[string]interface{} {
	p := map[string]interface{}{
		"airtableTokenApi_accessToken": "patXYZ",
		"airtableTokenApi_baseUrl":     srvURL,
		"base":                         map[string]interface{}{"__rl": true, "value": "https://airtable.com/appBASE1/tblTABLE1/viwX", "mode": "url"},
		"table":                        map[string]interface{}{"__rl": true, "value": "https://airtable.com/appBASE1/tblTABLE1/viwX", "mode": "url"},
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func record(id string, fields map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"id": id, "createdTime": "2024-01-01T00:00:00.000Z", "fields": fields}
}

func TestAirtableCreate(t *testing.T) {
	reqs, srv := airtableFake(t, func(r *http.Request, body map[string]interface{}) interface{} {
		return record("rec1", body["fields"].(map[string]interface{}))
	})
	items := []model.DataItem{{JSON: map[string]interface{}{"name": "Ada", "age": float64(36)}}}
	out, err := NewAirtableNode().Execute(items, atParams(srv.URL, map[string]interface{}{
		"operation": "create",
		"columns": map[string]interface{}{
			"mappingMode": "defineBelow",
			"value":       map[string]interface{}{"Name": "={{ $json.name }}", "Age": "={{ $json.age }}"},
		},
		"options": map[string]interface{}{"typecast": true},
	}))
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"id": "rec1", "createdTime": "2024-01-01T00:00:00.000Z", "Name": "Ada", "Age": float64(36)}, out[0].JSON)
	req := (*reqs)[0]
	assert.Equal(t, "POST", req.Method)
	assert.Equal(t, "/v0/appBASE1/tblTABLE1", req.Path)
	assert.Equal(t, "Bearer patXYZ", req.Auth)
	assert.Equal(t, true, req.Body["typecast"])
}

func TestAirtableAutoMapUpsertSearch(t *testing.T) {
	reqs, srv := airtableFake(t, func(r *http.Request, body map[string]interface{}) interface{} {
		switch r.URL.Path {
		case "/v0/appBASE1/tblTABLE1/listRecords":
			if body["offset"] == nil && body["maxRecords"] == nil {
				return map[string]interface{}{"records": []interface{}{record("r1", map[string]interface{}{"Name": "A"})}, "offset": "o2"}
			}
			return map[string]interface{}{"records": []interface{}{record("r2", map[string]interface{}{"Name": "B"})}}
		default:
			recs, _ := body["records"].([]interface{})
			out := []interface{}{}
			for _, rr := range recs {
				m := rr.(map[string]interface{})
				out = append(out, record("rU", m["fields"].(map[string]interface{})))
			}
			return map[string]interface{}{"records": out}
		}
	})
	n := NewAirtableNode()
	items := []model.DataItem{{JSON: map[string]interface{}{"Email": "ada@example.com", "Name": "Ada", "skip": "x"}}}
	out, err := n.Execute(items, atParams(srv.URL, map[string]interface{}{
		"operation": "upsert",
		"columns":   map[string]interface{}{"mappingMode": "autoMapInputData", "value": map[string]interface{}{}, "matchingColumns": []interface{}{"Email"}},
		"options":   map[string]interface{}{"ignoreFields": "skip"},
	}))
	require.NoError(t, err)
	assert.Equal(t, "Ada", out[0].JSON["Name"])
	up := (*reqs)[0]
	assert.Equal(t, "PATCH", up.Method)
	assert.Equal(t, map[string]interface{}{"fieldsToMergeOn": []interface{}{"Email"}}, up.Body["performUpsert"])
	fields := up.Body["records"].([]interface{})[0].(map[string]interface{})["fields"].(map[string]interface{})
	assert.NotContains(t, fields, "skip")

	out, err = n.Execute(nil, atParams(srv.URL, map[string]interface{}{
		"operation": "search", "filterByFormula": "{Name} != ''",
		"sort":    map[string]interface{}{"property": []interface{}{map[string]interface{}{"field": "Name", "direction": "desc"}}},
		"options": map[string]interface{}{"fields": []interface{}{"Name"}},
	}))
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, map[string]interface{}{"id": "r2", "createdTime": "2024-01-01T00:00:00.000Z", "Name": "B"}, out[1].JSON)
	s1 := (*reqs)[1]
	assert.Equal(t, "POST", s1.Method)
	assert.Equal(t, "{Name} != ''", s1.Body["filterByFormula"])
	assert.Equal(t, []interface{}{"Name"}, s1.Body["fields"])
	assert.Equal(t, "o2", (*reqs)[2].Body["offset"])

	_, err = n.Execute(nil, atParams(srv.URL, map[string]interface{}{"operation": "search", "returnAll": false, "limit": float64(1)}))
	require.NoError(t, err)
	assert.Equal(t, float64(1), (*reqs)[3].Body["maxRecords"])
}

func TestAirtableGetUpdateDelete(t *testing.T) {
	reqs, srv := airtableFake(t, func(r *http.Request, body map[string]interface{}) interface{} {
		switch r.Method {
		case "GET":
			if r.URL.Path == "/v0/appB/Contacts" {
				return map[string]interface{}{"records": []interface{}{
					record("r1", map[string]interface{}{"Email": "x@example.com"}),
					record("r2", map[string]interface{}{"Email": "ada@example.com"}),
				}}
			}
			return record("rec9", map[string]interface{}{"Name": "Ada"})
		case "DELETE":
			return map[string]interface{}{"id": "rec9", "deleted": true}
		}
		recs := body["records"].([]interface{})
		m := recs[0].(map[string]interface{})
		return map[string]interface{}{"records": []interface{}{record(m["id"].(string), m["fields"].(map[string]interface{}))}}
	})
	n := NewAirtableNode()
	base := map[string]interface{}{"base": map[string]interface{}{"__rl": true, "value": "appB", "mode": "id"}, "table": map[string]interface{}{"__rl": true, "value": "Contacts", "mode": "list"}}
	with := func(extra map[string]interface{}) map[string]interface{} {
		p := atParams(srv.URL, base)
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	out, err := n.Execute(nil, with(map[string]interface{}{"operation": "get", "id": "rec9"}))
	require.NoError(t, err)
	assert.Equal(t, "Ada", out[0].JSON["Name"])
	assert.Equal(t, "/v0/appB/Contacts/rec9", (*reqs)[0].Path)

	out, err = n.Execute(nil, with(map[string]interface{}{"operation": "deleteRecord", "id": "rec9"}))
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"id": "rec9", "deleted": true}, out[0].JSON)

	out, err = n.Execute(nil, with(map[string]interface{}{"operation": "update", "columns": map[string]interface{}{
		"mappingMode": "defineBelow", "value": map[string]interface{}{"id": "rec9", "Name": "Ada L."}, "matchingColumns": []interface{}{"id"},
	}}))
	require.NoError(t, err)
	assert.Equal(t, "Ada L.", out[0].JSON["Name"])
	upd := (*reqs)[2]
	assert.Equal(t, "PATCH", upd.Method)
	assert.Equal(t, []interface{}{map[string]interface{}{"id": "rec9", "fields": map[string]interface{}{"Name": "Ada L."}}}, upd.Body["records"])

	out, err = n.Execute(nil, with(map[string]interface{}{"operation": "update", "columns": map[string]interface{}{
		"mappingMode": "defineBelow", "value": map[string]interface{}{"Email": "ada@example.com", "Name": "Ada"}, "matchingColumns": []interface{}{"Email"},
	}}))
	require.NoError(t, err)
	assert.Equal(t, "r2", out[0].JSON["id"])
}

func TestAirtableNeedsCredential(t *testing.T) {
	_, err := NewAirtableNode().Execute(nil, map[string]interface{}{"operation": "get"})
	assert.ErrorContains(t, err, "credential")
}

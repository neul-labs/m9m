package google

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

func driveParams(srvURL string, extra map[string]interface{}) map[string]interface{} {
	p := map[string]interface{}{
		"googleDriveOAuth2Api_accessToken": "drive-token",
		"googleDriveOAuth2Api_baseUrl":     srvURL,
	}
	for k, v := range extra {
		p[k] = v
	}
	return p
}

func rl(value, mode string) map[string]interface{} {
	return map[string]interface{}{"__rl": true, "value": value, "mode": mode}
}

func TestDriveUpload(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		writeJSON(w, map[string]interface{}{"kind": "drive#file", "id": "file-1", "name": "notes.txt", "mimeType": "text/plain"})
	})
	items := []model.DataItem{{
		JSON: map[string]interface{}{"title": "notes.txt"},
		Binary: map[string]model.BinaryData{"data": {
			Data: base64.StdEncoding.EncodeToString([]byte("hello drive")), MimeType: "text/plain", FileName: "orig.txt",
		}},
	}}
	out, err := NewGoogleDriveNode().Execute(items, driveParams(srv.URL, map[string]interface{}{
		"name":     "={{ $json.title }}",
		"driveId":  rl("My Drive", "list"),
		"folderId": rl("https://drive.google.com/drive/folders/folder-9", "url"),
		"options":  map[string]interface{}{},
	}))
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"kind": "drive#file", "id": "file-1", "name": "notes.txt", "mimeType": "text/plain"}, out[0].JSON)

	req := f.requests[0]
	assert.Equal(t, "POST", req.Method)
	assert.Equal(t, "/upload/drive/v3/files", req.Path)
	assert.Contains(t, req.Query, "uploadType=multipart")
	assert.Equal(t, "Bearer drive-token", req.Auth)
	mt, params, err := mime.ParseMediaType(req.ContentType)
	require.NoError(t, err)
	assert.Equal(t, "multipart/related", mt)
	mr := multipart.NewReader(strings.NewReader(string(req.Body)), params["boundary"])
	part, err := mr.NextPart()
	require.NoError(t, err)
	var meta map[string]interface{}
	require.NoError(t, json.NewDecoder(part).Decode(&meta))
	assert.Equal(t, "notes.txt", meta["name"])
	assert.Equal(t, []interface{}{"folder-9"}, meta["parents"])
	part, err = mr.NextPart()
	require.NoError(t, err)
	content, _ := io.ReadAll(part)
	assert.Equal(t, "hello drive", string(content))
}

func TestDriveDownload(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if r.URL.Query().Get("alt") == "media" {
			w.Header().Set("Content-Type", "application/pdf")
			_, _ = w.Write([]byte("%PDF-1.4"))
			return
		}
		writeJSON(w, map[string]interface{}{"mimeType": "application/pdf", "name": "doc.pdf"})
	})
	items := []model.DataItem{{JSON: map[string]interface{}{"fid": "abc"}}}
	out, err := NewGoogleDriveNode().Execute(items, driveParams(srv.URL, map[string]interface{}{
		"operation": "download",
		"fileId":    map[string]interface{}{"__rl": true, "value": "={{ $json.fid }}", "mode": "id"},
		"options":   map[string]interface{}{"binaryPropertyName": "file"},
	}))
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "abc", out[0].JSON["fid"])
	bin := out[0].Binary["file"]
	assert.Equal(t, "doc.pdf", bin.FileName)
	assert.Equal(t, "application/pdf", bin.MimeType)
	data, _ := base64.StdEncoding.DecodeString(bin.Data)
	assert.Equal(t, "%PDF-1.4", string(data))
	assert.Equal(t, "/drive/v3/files/abc", f.requests[1].Path)
	assert.Contains(t, f.requests[1].Query, "alt=media")
}

func TestDriveDownloadExportsGoogleDocs(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		if strings.HasSuffix(r.URL.Path, "/export") {
			_, _ = w.Write([]byte("docx-bytes"))
			return
		}
		writeJSON(w, map[string]interface{}{"mimeType": "application/vnd.google-apps.document", "name": "Plan"})
	})
	out, err := NewGoogleDriveNode().Execute(nil, driveParams(srv.URL, map[string]interface{}{
		"operation": "download", "fileId": rl("doc1", "id"),
	}))
	require.NoError(t, err)
	assert.Equal(t, "/drive/v3/files/doc1/export", f.requests[1].Path)
	assert.Contains(t, f.requests[1].Query, "wordprocessingml")
	assert.Equal(t, "Plan", out[0].Binary["data"].FileName)
}

func TestDriveDeleteShareSearchFolder(t *testing.T) {
	f, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/permissions"):
			writeJSON(w, map[string]interface{}{"kind": "drive#permission", "id": "perm1", "type": "user", "role": "writer"})
		case r.Method == "GET" && r.URL.Path == "/drive/v3/files":
			if r.URL.Query().Get("pageToken") == "" {
				writeJSON(w, map[string]interface{}{"nextPageToken": "p2", "files": []map[string]string{{"id": "a", "name": "report-1"}}})
			} else {
				writeJSON(w, map[string]interface{}{"files": []map[string]string{{"id": "b", "name": "report-2"}}})
			}
		case r.Method == "POST" && r.URL.Path == "/drive/v3/files":
			writeJSON(w, map[string]interface{}{"kind": "drive#file", "id": "fold1", "name": "Reports", "mimeType": driveFolderMime})
		default:
			writeJSON(w, map[string]interface{}{})
		}
	})
	n := NewGoogleDriveNode()

	out, err := n.Execute(nil, driveParams(srv.URL, map[string]interface{}{"operation": "deleteFile", "fileId": rl("f1", "id")}))
	require.NoError(t, err)
	assert.Equal(t, map[string]interface{}{"fileId": "f1", "success": true}, out[0].JSON)
	assert.Equal(t, "PATCH", f.requests[0].Method)
	assert.JSONEq(t, `{"trashed":true}`, string(f.requests[0].Body))

	_, err = n.Execute(nil, driveParams(srv.URL, map[string]interface{}{
		"operation": "deleteFile", "fileId": rl("f2", "id"), "options": map[string]interface{}{"deletePermanently": true},
	}))
	require.NoError(t, err)
	assert.Equal(t, "DELETE", f.requests[1].Method)

	out, err = n.Execute(nil, driveParams(srv.URL, map[string]interface{}{
		"operation": "share", "fileId": rl("f3", "id"),
		"permissionsUi": map[string]interface{}{"permissionsValues": map[string]interface{}{"role": "writer", "type": "user", "emailAddress": "ada@example.com"}},
		"options":       map[string]interface{}{"sendNotificationEmail": false},
	}))
	require.NoError(t, err)
	assert.Equal(t, "perm1", out[0].JSON["id"])
	share := f.requests[2]
	assert.Equal(t, "/drive/v3/files/f3/permissions", share.Path)
	assert.Contains(t, share.Query, "sendNotificationEmail=false")
	assert.JSONEq(t, `{"role":"writer","type":"user","emailAddress":"ada@example.com"}`, string(share.Body))

	out, err = n.Execute(nil, driveParams(srv.URL, map[string]interface{}{
		"resource": "fileFolder", "searchMethod": "name", "queryString": "report",
		"returnAll": true, "filter": map[string]interface{}{"folderId": rl("root", "list"), "whatToSearch": "files"},
	}))
	require.NoError(t, err)
	require.Len(t, out, 2)
	assert.Equal(t, "report-2", out[1].JSON["name"])
	q := f.requests[3]
	assert.Contains(t, q.Query, "q=name+contains+%27report%27+and+%27root%27+in+parents+and+mimeType+%21%3D+%27application%2Fvnd.google-apps.folder%27+and+trashed+%3D+false")
	assert.Contains(t, q.Query, "fields=nextPageToken%2C+files%28id%2C+name%29")

	out, err = n.Execute(nil, driveParams(srv.URL, map[string]interface{}{
		"resource": "folder", "name": "Reports", "driveId": rl("My Drive", "list"), "folderId": rl("root", "list"),
	}))
	require.NoError(t, err)
	assert.Equal(t, "fold1", out[0].JSON["id"])
	create := f.requests[len(f.requests)-1]
	assert.JSONEq(t, `{"name":"Reports","mimeType":"application/vnd.google-apps.folder","parents":["root"]}`, string(create.Body))
}

func TestDriveMissingBinary(t *testing.T) {
	_, srv := newFake(t, func(w http.ResponseWriter, r *http.Request, body []byte) {})
	_, err := NewGoogleDriveNode().Execute([]model.DataItem{{JSON: map[string]interface{}{}}}, driveParams(srv.URL, map[string]interface{}{"name": "x"}))
	assert.ErrorContains(t, err, `binary property "data"`)
}

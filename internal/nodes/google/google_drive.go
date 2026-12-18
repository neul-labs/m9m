package google

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
	"github.com/neul-labs/m9m/internal/nodes/email"
)

const (
	driveBaseURLEnv     = "M9M_GOOGLE_DRIVE_BASE_URL"
	driveDefaultBaseURL = "https://www.googleapis.com"
	driveNodeName       = "Google Drive"
	driveFolderMime     = "application/vnd.google-apps.folder"
)

// Default export formats for Google Workspace files, as in n8n's
// googleFileConversion option.
var driveExportDefaults = map[string]struct{ option, mime string }{
	"application/vnd.google-apps.document":     {"docsToFormat", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
	"application/vnd.google-apps.spreadsheet":  {"sheetsToFormat", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
	"application/vnd.google-apps.presentation": {"slidesToFormat", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
	"application/vnd.google-apps.drawing":      {"drawingsToFormat", "image/jpeg"},
}

// GoogleDriveNode implements n8n-nodes-base.googleDrive (typeVersion 3).
type GoogleDriveNode struct {
	*base.BaseNode
	httpClient *http.Client
}

// NewGoogleDriveNode creates a Google Drive node.
func NewGoogleDriveNode() *GoogleDriveNode {
	return &GoogleDriveNode{
		BaseNode: base.NewBaseNode(base.NodeDescription{
			Name:        driveNodeName,
			Description: "Upload, download, search and share Google Drive files and folders",
			Category:    "productivity",
		}),
		httpClient: newHTTPClient(),
	}
}

// Execute runs the node once per input item.
func (n *GoogleDriveNode) Execute(items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	return n.ExecuteWithContext(context.Background(), items, params)
}

// ExecuteWithContext runs the node once per input item.
func (n *GoogleDriveNode) ExecuteWithContext(ctx context.Context, items []model.DataItem, params map[string]interface{}) ([]model.DataItem, error) {
	cred := base.Credential(params, "googleDriveOAuth2Api")
	token, err := OAuthToken(cred)
	if err != nil {
		return nil, fmt.Errorf("google drive: %w", err)
	}
	c := &apiClient{
		http:    n.httpClient,
		baseURL: base.ServiceBaseURL(cred, driveBaseURLEnv, driveDefaultBaseURL),
		token:   token,
		ctx:     ctx,
	}
	if len(items) == 0 {
		items = []model.DataItem{{JSON: map[string]interface{}{}}}
	}
	var out []model.DataItem
	for i := range items {
		p, err := base.ResolveItemParams(params, driveNodeName, items, i)
		if err != nil {
			return nil, fmt.Errorf("google drive: item %d: %w", i, err)
		}
		res, err := driveItem(c, p, items[i])
		if err != nil {
			return nil, fmt.Errorf("google drive: item %d: %w", i, err)
		}
		out = append(out, pair(res, i)...)
	}
	return out, nil
}

func driveID(v interface{}) string {
	return RLValue(v, driveIDFromURL)
}

// parentFolder is n8n's setParentFolder: the folder, else the shared drive,
// else root.
func parentFolder(p map[string]interface{}) string {
	folder := driveID(p["folderId"])
	drive := driveID(p["driveId"])
	if folder != "" && folder != "root" {
		return folder
	}
	if drive != "" && drive != "My Drive" {
		return drive
	}
	return "root"
}

func allDrives() url.Values {
	return url.Values{"supportsAllDrives": {"true"}}
}

func driveItem(c *apiClient, p map[string]interface{}, item model.DataItem) ([]model.DataItem, error) {
	resource := str(p["resource"])
	if resource == "" {
		resource = "file"
	}
	op := str(p["operation"])
	opts := mapParam(p["options"])
	one := func(m map[string]interface{}, err error) ([]model.DataItem, error) {
		if err != nil {
			return nil, err
		}
		return []model.DataItem{jsonItem(m)}, nil
	}
	switch resource {
	case "file":
		if op == "" {
			op = "upload"
		}
		switch op {
		case "upload":
			return one(driveUpload(c, p, opts, item))
		case "createFromText":
			return one(driveCreateFromText(c, p, opts))
		case "download":
			return driveDownload(c, p, opts, item)
		case "deleteFile":
			return one(driveDelete(c, driveID(p["fileId"]), opts))
		case "share":
			return one(driveShare(c, driveID(p["fileId"]), p, opts))
		case "copy":
			return one(driveCopy(c, p, opts))
		}
	case "folder":
		if op == "" {
			op = "create"
		}
		switch op {
		case "create":
			body := map[string]interface{}{
				"name":     str(p["name"]),
				"mimeType": driveFolderMime,
				"parents":  []string{parentFolder(p)},
			}
			if color := str(opts["folderColorRgb"]); color != "" {
				body["folderColorRgb"] = color
			}
			qs := allDrives()
			if !boolParam(opts["simplifyOutput"], true) {
				qs.Set("fields", "*")
			}
			return one(c.json("POST", "/drive/v3/files", qs, body))
		case "deleteFolder":
			return one(driveDelete(c, driveID(p["folderNoRootId"]), opts))
		case "share":
			return one(driveShare(c, driveID(p["folderNoRootId"]), p, opts))
		}
	case "fileFolder":
		if op == "" {
			op = "search"
		}
		if op == "search" {
			return driveSearch(c, p, opts)
		}
	}
	return nil, fmt.Errorf("unsupported operation %q for resource %q", op, resource)
}

// multipartUpload creates a file with one multipart/related request.
func multipartUpload(c *apiClient, meta map[string]interface{}, content []byte, contentType string, qs url.Values) (map[string]interface{}, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mh := textproto.MIMEHeader{}
	mh.Set("Content-Type", "application/json; charset=UTF-8")
	w, _ := mw.CreatePart(mh)
	metaJSON, _ := json.Marshal(meta)
	_, _ = w.Write(metaJSON)
	fh := textproto.MIMEHeader{}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	fh.Set("Content-Type", contentType)
	w, _ = mw.CreatePart(fh)
	_, _ = w.Write(content)
	_ = mw.Close()

	qs.Set("uploadType", "multipart")
	_, data, err := c.do("POST", "/upload/drive/v3/files", qs, &body, "multipart/related; boundary="+mw.Boundary())
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return out, nil
}

func driveUpload(c *apiClient, p, opts map[string]interface{}, item model.DataItem) (map[string]interface{}, error) {
	prop := str(p["inputDataFieldName"])
	if prop == "" {
		prop = "data"
	}
	bin, ok := item.Binary[prop]
	if !ok {
		return nil, fmt.Errorf("binary property %q does not exist on the input item", prop)
	}
	content, err := base64.StdEncoding.DecodeString(bin.Data)
	if err != nil {
		return nil, fmt.Errorf("binary property %q: %w", prop, err)
	}
	name := str(p["name"])
	if name == "" {
		name = bin.FileName
	}
	meta := map[string]interface{}{
		"name":     name,
		"parents":  []string{parentFolder(p)},
		"mimeType": bin.MimeType,
	}
	if bin.FileName != "" {
		meta["originalFilename"] = bin.FileName
	}
	qs := allDrives()
	if !boolParam(opts["simplifyOutput"], true) {
		qs.Set("fields", "*")
	}
	if boolParam(opts["keepRevisionForever"], false) {
		qs.Set("keepRevisionForever", "true")
	}
	if v := str(opts["ocrLanguage"]); v != "" {
		qs.Set("ocrLanguage", v)
	}
	if boolParam(opts["useContentAsIndexableText"], false) {
		qs.Set("useContentAsIndexableText", "true")
	}
	return multipartUpload(c, meta, content, bin.MimeType, qs)
}

func driveCreateFromText(c *apiClient, p, opts map[string]interface{}) (map[string]interface{}, error) {
	name := str(p["name"])
	if name == "" {
		name = "Untitled"
	}
	meta := map[string]interface{}{
		"name":     name,
		"parents":  []string{parentFolder(p)},
		"mimeType": "text/plain",
	}
	if boolParam(opts["convertToGoogleDocument"], false) {
		meta["mimeType"] = "application/vnd.google-apps.document"
	}
	qs := allDrives()
	if !boolParam(opts["simplifyOutput"], true) {
		qs.Set("fields", "*")
	}
	return multipartUpload(c, meta, []byte(str(p["content"])), "text/plain", qs)
}

func driveDownload(c *apiClient, p, opts map[string]interface{}, item model.DataItem) ([]model.DataItem, error) {
	id := driveID(p["fileId"])
	if id == "" {
		return nil, fmt.Errorf("fileId is required")
	}
	meta, err := c.json("GET", "/drive/v3/files/"+url.PathEscape(id), url.Values{"fields": {"mimeType,name"}, "supportsTeamDrives": {"true"}, "supportsAllDrives": {"true"}}, nil)
	if err != nil {
		return nil, err
	}
	fileMime := str(meta["mimeType"])
	var (
		resp *http.Response
		data []byte
	)
	if conv, ok := driveExportDefaults[fileMime]; ok {
		target := conv.mime
		if v := str(mapParam(mapParam(opts["googleFileConversion"])["conversion"])[conv.option]); v != "" {
			target = v
		}
		resp, data, err = c.do("GET", "/drive/v3/files/"+url.PathEscape(id)+"/export", url.Values{"mimeType": {target}}, nil, "")
		fileMime = target
	} else {
		qs := allDrives()
		qs.Set("alt", "media")
		resp, data, err = c.do("GET", "/drive/v3/files/"+url.PathEscape(id), qs, nil, "")
		if ct := resp.Header.Get("Content-Type"); err == nil && ct != "" && fileMime == "" {
			fileMime = ct
		}
	}
	if err != nil {
		return nil, err
	}
	fileName := str(opts["fileName"])
	if fileName == "" {
		fileName = str(meta["name"])
	}
	prop := str(opts["binaryPropertyName"])
	if prop == "" {
		prop = str(p["binaryPropertyName"])
	}
	if prop == "" {
		prop = "data"
	}
	out := model.DataItem{JSON: map[string]interface{}{}, Binary: map[string]model.BinaryData{}}
	for k, v := range item.JSON {
		out.JSON[k] = v
	}
	for k, v := range item.Binary {
		out.Binary[k] = v
	}
	if _, params, perr := mime.ParseMediaType(fileMime); perr == nil && len(params) > 0 {
		fileMime = strings.SplitN(fileMime, ";", 2)[0]
	}
	out.Binary[prop] = email.NewBinaryData(data, fileName, fileMime)
	return []model.DataItem{out}, nil
}

// driveDelete trashes a file or folder, or deletes it for good with
// options.deletePermanently. Output is n8n's {fileId, success: true}.
func driveDelete(c *apiClient, id string, opts map[string]interface{}) (map[string]interface{}, error) {
	if id == "" {
		return nil, fmt.Errorf("file or folder id is required")
	}
	var err error
	if boolParam(opts["deletePermanently"], false) {
		_, err = c.json("DELETE", "/drive/v3/files/"+url.PathEscape(id), allDrives(), nil)
	} else {
		_, err = c.json("PATCH", "/drive/v3/files/"+url.PathEscape(id), allDrives(), map[string]interface{}{"trashed": true})
	}
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"fileId": id, "success": true}, nil
}

// driveShare creates a permission from permissionsUi.permissionsValues;
// options (emailMessage, sendNotificationEmail, transferOwnership...) are
// sent as query parameters, as n8n does.
func driveShare(c *apiClient, id string, p, opts map[string]interface{}) (map[string]interface{}, error) {
	if id == "" {
		return nil, fmt.Errorf("file or folder id is required")
	}
	body := map[string]interface{}{}
	switch v := mapParam(p["permissionsUi"])["permissionsValues"].(type) {
	case map[string]interface{}:
		for k, val := range v {
			body[k] = val
		}
	case []interface{}:
		if len(v) > 0 {
			for k, val := range mapParam(v[0]) {
				body[k] = val
			}
		}
	}
	qs := allDrives()
	for k, v := range opts {
		qs.Set(k, str(v))
	}
	return c.json("POST", "/drive/v3/files/"+url.PathEscape(id)+"/permissions", qs, body)
}

func driveCopy(c *apiClient, p, opts map[string]interface{}) (map[string]interface{}, error) {
	id := driveID(p["fileId"])
	body := map[string]interface{}{}
	if name := str(p["name"]); name != "" {
		body["name"] = name
	}
	if !boolParam(p["sameFolder"], true) {
		body["parents"] = []string{parentFolder(p)}
	}
	if v, ok := opts["copyRequiresWriterPermission"]; ok {
		body["copyRequiresWriterPermission"] = boolParam(v, false)
	}
	if v := str(opts["description"]); v != "" {
		body["description"] = v
	}
	return c.json("POST", "/drive/v3/files/"+url.PathEscape(id)+"/copy", allDrives(), body)
}

func escapeDriveQuery(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", `\'`)
}

// driveSearch is n8n v3's fileFolder search.
func driveSearch(c *apiClient, p, opts map[string]interface{}) ([]model.DataItem, error) {
	var q []string
	method := str(p["searchMethod"])
	if method == "" {
		method = "name"
	}
	if qsStr := str(p["queryString"]); qsStr != "" {
		if method == "name" {
			q = append(q, fmt.Sprintf("name contains '%s'", escapeDriveQuery(qsStr)))
		} else {
			q = append(q, qsStr)
		}
	}
	filter := mapParam(p["filter"])
	drive := driveID(filter["driveId"])
	if folder := driveID(filter["folderId"]); folder != "" {
		if folder == "root" && drive != "" && drive != "My Drive" {
			folder = drive
		}
		q = append(q, fmt.Sprintf("'%s' in parents", escapeDriveQuery(folder)))
	}
	switch str(filter["whatToSearch"]) {
	case "folders":
		q = append(q, "mimeType = '"+driveFolderMime+"'")
	case "files":
		q = append(q, "mimeType != '"+driveFolderMime+"'")
	}
	if types := stringList(filter["fileTypes"]); len(types) > 0 && types[0] != "*" {
		var ors []string
		for _, t := range types {
			ors = append(ors, fmt.Sprintf("mimeType = '%s'", escapeDriveQuery(t)))
		}
		if len(ors) == 1 {
			q = append(q, ors[0])
		} else {
			q = append(q, "("+strings.Join(ors, " or ")+")")
		}
	}
	if !boolParam(filter["includeTrashed"], false) {
		q = append(q, "trashed = false")
	}

	fields := stringList(opts["fields"])
	if len(fields) == 0 {
		fields = []string{"id", "name"}
	}
	qs := url.Values{
		"q":                         {strings.Join(q, " and ")},
		"fields":                    {"nextPageToken, files(" + strings.Join(fields, ", ") + ")"},
		"supportsAllDrives":         {"true"},
		"includeItemsFromAllDrives": {"true"},
	}
	if drive != "" && drive != "My Drive" {
		qs.Set("driveId", drive)
		qs.Set("corpora", "drive")
	}

	returnAll := boolParam(p["returnAll"], false)
	limit := intParam(p["limit"], 50)
	var out []model.DataItem
	for {
		if returnAll {
			qs.Set("pageSize", "1000")
		} else {
			qs.Set("pageSize", fmt.Sprint(limit-len(out)))
		}
		res, err := c.json("GET", "/drive/v3/files", qs, nil)
		if err != nil {
			return nil, err
		}
		files, _ := res["files"].([]interface{})
		for _, f := range files {
			out = append(out, jsonItem(mapParam(f)))
		}
		next := str(res["nextPageToken"])
		if next == "" || (!returnAll && len(out) >= limit) {
			break
		}
		qs.Set("pageToken", next)
	}
	if !returnAll && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ResolvesOwnExpressions tells the engine to pass raw parameters: the node
// resolves n8n expressions itself, once per input item.
func (n *GoogleDriveNode) ResolvesOwnExpressions() bool { return true }

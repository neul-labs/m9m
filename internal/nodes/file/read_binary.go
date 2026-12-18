package file

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/neul-labs/m9m/internal/expressions"
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// ReadBinaryFileNode reads binary files from the filesystem with enhanced security and features
type ReadBinaryFileNode struct {
	*base.BaseNode
	evaluator          *expressions.GojaExpressionEvaluator
	allowedDirectories []string // Security: restrict file access to specific directories
	maxFileSize        int64    // Security: limit maximum file size
}

// NewReadBinaryFileNode creates a new ReadBinaryFileNode instance
func NewReadBinaryFileNode() *ReadBinaryFileNode {
	return &ReadBinaryFileNode{
		BaseNode:           base.NewBaseNode(base.NodeDescription{Name: "Read Binary File", Description: "n8n-nodes-base.readBinaryFile", Category: "core"}),
		evaluator:          expressions.NewGojaExpressionEvaluator(expressions.DefaultEvaluatorConfig()),
		allowedDirectories: []string{"/tmp", "/var/tmp", "./data", "./uploads"}, // Default allowed directories
		maxFileSize:        100 * 1024 * 1024,                                   // 100MB default limit
	}
}

// Execute reads binary files and returns the data with comprehensive metadata
func (n *ReadBinaryFileNode) Execute(inputData []model.DataItem, nodeParams map[string]interface{}) ([]model.DataItem, error) {
	var results []model.DataItem

	for _, item := range inputData {
		// Create expression context
		context := &expressions.ExpressionContext{
			ActiveNodeName:      "Read Binary File",
			RunIndex:            0,
			ItemIndex:           0,
			Mode:                expressions.ModeManual,
			ConnectionInputData: []model.DataItem{item},
			AdditionalKeys:      &expressions.AdditionalKeys{},
		}

		// Evaluate file path
		filePathExpr, ok := nodeParams["filePath"].(string)
		if !ok {
			return nil, n.CreateError("filePath parameter is required", map[string]interface{}{
				"nodeParams": nodeParams,
			})
		}

		filePath, err := n.evaluator.EvaluateExpression(filePathExpr, context)
		if err != nil {
			return nil, n.CreateError("failed to evaluate file path", map[string]interface{}{
				"expression": filePathExpr,
				"error":      err.Error(),
			})
		}

		filePathStr, ok := filePath.(string)
		if !ok {
			return nil, n.CreateError("file path must be a string", map[string]interface{}{
				"filePath": filePath,
				"type":     fmt.Sprintf("%T", filePath),
			})
		}

		// Security validation
		if err := n.validateFilePath(filePathStr); err != nil {
			return nil, n.CreateError("invalid file path", map[string]interface{}{
				"path":  filePathStr,
				"error": err.Error(),
			})
		}

		// Read file
		data, fileInfo, err := n.readFile(filePathStr)
		if err != nil {
			return nil, n.CreateError("failed to read file", map[string]interface{}{
				"path":  filePathStr,
				"error": err.Error(),
			})
		}

		// Process encoding if specified
		encoding, _ := nodeParams["encoding"].(string)
		if encoding == "" {
			encoding = "binary"
		}

		processedData, err := n.processEncoding(data, encoding)
		if err != nil {
			return nil, n.CreateError("failed to process encoding", map[string]interface{}{
				"encoding": encoding,
				"error":    err.Error(),
			})
		}

		// Calculate file hashes if requested
		includeHashes, _ := nodeParams["includeHashes"].(bool)
		var hashes map[string]string
		if includeHashes {
			hashes = n.calculateHashes(data)
		}

		// Create result item
		resultItem := model.DataItem{
			JSON: map[string]interface{}{
				"data":     processedData,
				"filePath": filePathStr,
				"fileName": filepath.Base(filePathStr),
				"size":     fileInfo.Size(),
				"encoding": encoding,
				"mimeType": n.detectMimeType(filePathStr),
				"modTime":  fileInfo.ModTime().Format(time.RFC3339),
				"readAt":   time.Now().UTC().Format(time.RFC3339),
			},
			Binary: map[string]model.BinaryData{
				"data": {
					Data:     base64.StdEncoding.EncodeToString(data),
					MimeType: n.detectMimeType(filePathStr),
					FileName: filepath.Base(filePathStr),
				},
			},
		}

		if hashes != nil {
			resultItem.JSON["hashes"] = hashes
		}

		results = append(results, resultItem)
	}

	return results, nil
}

// validateFilePath ensures the file path is safe and allowed
func (n *ReadBinaryFileNode) validateFilePath(path string) error {
	// Prevent directory traversal attacks
	if strings.Contains(path, "..") {
		return fmt.Errorf("directory traversal not allowed")
	}

	// Get absolute path for validation
	absPath, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("failed to resolve absolute path: %w", err)
	}

	// Check if path is within allowed directories
	allowed := false
	for _, allowedDir := range n.allowedDirectories {
		allowedAbs, err := filepath.Abs(allowedDir)
		if err != nil {
			continue
		}
		if strings.HasPrefix(absPath, allowedAbs) {
			allowed = true
			break
		}
	}

	if !allowed {
		return fmt.Errorf("file access denied: path not in allowed directories")
	}

	return nil
}

// readFile reads the file and returns data and file info
func (n *ReadBinaryFileNode) readFile(path string) ([]byte, os.FileInfo, error) {
	// Check if file exists and get info
	fileInfo, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, fmt.Errorf("file does not exist")
		}
		return nil, nil, fmt.Errorf("failed to stat file: %w", err)
	}

	// Check if it's a regular file
	if !fileInfo.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("not a regular file")
	}

	// Check file size limit
	if fileInfo.Size() > n.maxFileSize {
		return nil, nil, fmt.Errorf("file too large: %d bytes (max: %d)", fileInfo.Size(), n.maxFileSize)
	}

	// Read file
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read file: %w", err)
	}

	return data, fileInfo, nil
}

// processEncoding converts the data to the requested encoding
func (n *ReadBinaryFileNode) processEncoding(data []byte, encoding string) (interface{}, error) {
	switch strings.ToLower(encoding) {
	case "binary", "":
		return data, nil
	case "base64":
		return base64.StdEncoding.EncodeToString(data), nil
	case "hex":
		return hex.EncodeToString(data), nil
	case "utf8", "text":
		return string(data), nil
	default:
		return nil, fmt.Errorf("unsupported encoding: %s", encoding)
	}
}

// calculateHashes calculates various hashes of the file data
func (n *ReadBinaryFileNode) calculateHashes(data []byte) map[string]string {
	hashes := make(map[string]string)

	// MD5
	md5Hash := md5.Sum(data)
	hashes["md5"] = hex.EncodeToString(md5Hash[:])

	// SHA1
	sha1Hash := sha1.Sum(data)
	hashes["sha1"] = hex.EncodeToString(sha1Hash[:])

	// SHA256
	sha256Hash := sha256.Sum256(data)
	hashes["sha256"] = hex.EncodeToString(sha256Hash[:])

	// SHA512
	sha512Hash := sha512.Sum512(data)
	hashes["sha512"] = hex.EncodeToString(sha512Hash[:])

	return hashes
}

// detectMimeType attempts to detect the MIME type of the file
func (n *ReadBinaryFileNode) detectMimeType(filePath string) string {
	ext := strings.ToLower(filepath.Ext(filePath))

	mimeTypes := map[string]string{
		".txt":  "text/plain",
		".json": "application/json",
		".xml":  "application/xml",
		".html": "text/html",
		".css":  "text/css",
		".js":   "application/javascript",
		".pdf":  "application/pdf",
		".png":  "image/png",
		".jpg":  "image/jpeg",
		".jpeg": "image/jpeg",
		".gif":  "image/gif",
		".svg":  "image/svg+xml",
		".zip":  "application/zip",
		".tar":  "application/x-tar",
		".gz":   "application/gzip",
		".csv":  "text/csv",
		".doc":  "application/msword",
		".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
		".xls":  "application/vnd.ms-excel",
		".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	}

	if mimeType, exists := mimeTypes[ext]; exists {
		return mimeType
	}

	return "application/octet-stream"
}

// ValidateParameters validates the node parameters
func (n *ReadBinaryFileNode) ValidateParameters(params map[string]interface{}) error {
	// Check required parameters
	if _, ok := params["filePath"]; !ok {
		return fmt.Errorf("filePath parameter is required")
	}

	// Validate encoding if provided
	if encoding, ok := params["encoding"]; ok {
		if encodingStr, ok := encoding.(string); ok {
			validEncodings := []string{"binary", "base64", "hex", "utf8", "text"}
			valid := false
			for _, validEnc := range validEncodings {
				if strings.ToLower(encodingStr) == validEnc {
					valid = true
					break
				}
			}
			if !valid {
				return fmt.Errorf("invalid encoding: %s. Valid encodings: %v", encodingStr, validEncodings)
			}
		}
	}

	return nil
}

// SetAllowedDirectories configures which directories are allowed for file access
func (n *ReadBinaryFileNode) SetAllowedDirectories(dirs []string) {
	n.allowedDirectories = dirs
}

// SetMaxFileSize configures the maximum allowed file size
func (n *ReadBinaryFileNode) SetMaxFileSize(size int64) {
	n.maxFileSize = size
}

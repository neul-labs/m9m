package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gorilla/websocket"

	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/tenancy"
)

// wsClient is one push connection and the tenant it belongs to.
type wsClient struct {
	conn   *websocket.Conn
	tenant string
}

// HandleWebSocket serves /api/v1/push. Each connection only receives
// updates for its own tenant.
func (s *APIServer) HandleWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		http.Error(w, "Failed to upgrade to WebSocket", http.StatusBadRequest)
		return
	}
	defer conn.Close()

	tenant, _ := tenancy.FromContext(r.Context())
	if tenant == "" {
		tenant = tenancy.DefaultID
	}
	clientID := fmt.Sprintf("client_%d", time.Now().UnixNano())
	client := &wsClient{conn: conn, tenant: tenant}
	s.wsMu.Lock()
	s.wsClients[clientID] = client
	s.wsMu.Unlock()
	defer func() {
		s.wsMu.Lock()
		delete(s.wsClients, clientID)
		s.wsMu.Unlock()
	}()

	s.writeWS(client, map[string]interface{}{
		"type": "connected",
		"data": map[string]interface{}{
			"clientId": clientID,
			"time":     time.Now().UTC().Format(time.RFC3339),
		},
	})

	for {
		_, message, err := conn.ReadMessage()
		if err != nil {
			break
		}

		var msg map[string]interface{}
		if err := json.Unmarshal(message, &msg); err == nil {
			s.writeWS(client, map[string]interface{}{
				"type": "response",
				"data": msg,
			})
		}
	}
}

// writeWS serialises writes (gorilla connections allow one writer).
func (s *APIServer) writeWS(c *wsClient, v interface{}) {
	s.wsWriteMu.Lock()
	defer s.wsWriteMu.Unlock()
	_ = c.conn.WriteJSON(v)
}

// BroadcastExecutionUpdate pushes an execution to the push clients of the
// execution's tenant (WorkspaceID, default tenant when empty).
func (s *APIServer) BroadcastExecutionUpdate(execution *model.WorkflowExecution) {
	tenant := execution.WorkspaceID
	if tenant == "" {
		tenant = tenancy.DefaultID
	}
	s.broadcastToTenant(tenant, execution)
}

func (s *APIServer) broadcastToTenant(tenant string, execution *model.WorkflowExecution) {
	message := map[string]interface{}{
		"type": "executionUpdate",
		"data": execution,
	}
	s.wsMu.RLock()
	targets := make([]*wsClient, 0, len(s.wsClients))
	for _, c := range s.wsClients {
		if c.tenant == tenant {
			targets = append(targets, c)
		}
	}
	s.wsMu.RUnlock()
	for _, c := range targets {
		s.writeWS(c, message)
	}
}

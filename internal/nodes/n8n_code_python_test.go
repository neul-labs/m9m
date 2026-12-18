package nodes

import (
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neul-labs/m9m/internal/model"
)

// TestN8nExportCodePython runs an n8n 1.x export with two Python Code nodes
// (manualTrigger -> Code v2 all items -> Code v2 each item) end to end.
func TestN8nExportCodePython(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 not available")
	}
	wf := loadWorkflow(t, filepath.Join("testdata", "n8n", "code_python.json"))

	input := []model.DataItem{
		{JSON: map[string]interface{}{"orderId": "A1", "customer": " Ada ", "price": float64(40), "qty": float64(3), "status": "paid"}},
		{JSON: map[string]interface{}{"orderId": "B2", "customer": "Bob", "price": float64(10), "qty": float64(2), "status": "refunded"}},
		{JSON: map[string]interface{}{"orderId": "C3", "customer": "Cy", "price": 12.5, "qty": float64(2), "status": "paid"}},
	}
	out := runWorkflow(t, wf, input)

	require.Len(t, out, 2)
	assert.Equal(t, map[string]interface{}{
		"orderId": "A1", "customer": "Ada", "total": float64(120), "tier": "gold", "label": "Ada (A1)",
	}, out[0].JSON)
	assert.Equal(t, map[string]interface{}{
		"orderId": "C3", "customer": "Cy", "total": float64(25), "tier": "standard", "label": "Cy (C3)",
	}, out[1].JSON)
	assert.Equal(t, map[string]interface{}{"item": 1}, out[1].PairedItem)

	// No paid orders: the first Code node outputs no items, so the second
	// does not run, as in n8n.
	out = runWorkflow(t, wf, input[1:2])
	assert.Empty(t, out)
}

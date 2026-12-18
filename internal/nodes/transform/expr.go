package transform

import (
	"github.com/neul-labs/m9m/internal/model"
	"github.com/neul-labs/m9m/internal/nodes/base"
)

// resolveItemParam resolves one n8n parameter value for items[index]. See
// base.ResolveItemParam.
func resolveItemParam(value interface{}, nodeName string, items []model.DataItem, index int) (interface{}, error) {
	return base.ResolveItemParam(value, nodeName, items, index)
}

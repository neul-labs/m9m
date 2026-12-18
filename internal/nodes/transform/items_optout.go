package transform

// These nodes resolve n8n expressions themselves (base.ResolveItemParams),
// so the engine passes them raw parameters.

func (n *LimitNode) ResolvesOwnExpressions() bool            { return true }
func (n *SortNode) ResolvesOwnExpressions() bool             { return true }
func (n *RemoveDuplicatesNode) ResolvesOwnExpressions() bool { return true }
func (n *SplitOutNode) ResolvesOwnExpressions() bool         { return true }
func (n *AggregateNode) ResolvesOwnExpressions() bool        { return true }
func (n *SummarizeNode) ResolvesOwnExpressions() bool        { return true }
func (n *RenameKeysNode) ResolvesOwnExpressions() bool       { return true }

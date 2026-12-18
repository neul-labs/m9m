package transform

// Set, IF, Filter and Switch resolve n8n expressions per item themselves;
// Code and Function parameters hold source code, which must reach the node
// unevaluated. The engine passes all of them raw parameters.

func (s *SetNode) ResolvesOwnExpressions() bool      { return true }
func (n *IfNode) ResolvesOwnExpressions() bool       { return true }
func (f *FilterNode) ResolvesOwnExpressions() bool   { return true }
func (s *SwitchNode) ResolvesOwnExpressions() bool   { return true }
func (c *CodeNode) ResolvesOwnExpressions() bool     { return true }
func (f *FunctionNode) ResolvesOwnExpressions() bool { return true }

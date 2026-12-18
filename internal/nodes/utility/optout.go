package utility

// These nodes resolve n8n expressions per item themselves
// (base.ResolveItemParams), so the engine passes them raw parameters.

func (n *DateTimeNode) ResolvesOwnExpressions() bool { return true }
func (n *CryptoNode) ResolvesOwnExpressions() bool   { return true }
func (n *MarkdownNode) ResolvesOwnExpressions() bool { return true }
func (n *HTMLNode) ResolvesOwnExpressions() bool     { return true }
func (n *XMLNode) ResolvesOwnExpressions() bool      { return true }

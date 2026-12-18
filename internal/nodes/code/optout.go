package code

// ResolvesOwnExpressions tells the engine to pass raw parameters: the code
// parameter is Python source and must not be evaluated as an expression.
func (n *PythonCodeNode) ResolvesOwnExpressions() bool { return true }

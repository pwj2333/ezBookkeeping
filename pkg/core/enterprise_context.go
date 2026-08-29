package core

const webContextEnterpriseScopeFieldKey = "ENTERPRISE_SCOPE"

// EnterpriseScope identifies the tenant and accounting book selected for a request.
// A zero ID means that the corresponding scope is not selected.
type EnterpriseScope struct {
	EnterpriseId int64 `json:"enterprise_id"`
	BookId       int64 `json:"book_id"`
}

// Valid reports whether the scope contains a usable enterprise identifier.
func (s EnterpriseScope) Valid() bool {
	return s.EnterpriseId > 0 && s.BookId >= 0
}

// SetEnterpriseScope stores the selected tenant scope in the request context.
func (c *WebContext) SetEnterpriseScope(scope EnterpriseScope) {
	c.Set(webContextEnterpriseScopeFieldKey, scope)
}

// GetEnterpriseScope returns the selected tenant scope, or an empty scope.
func (c *WebContext) GetEnterpriseScope() EnterpriseScope {
	value, exists := c.Get(webContextEnterpriseScopeFieldKey)
	if !exists {
		return EnterpriseScope{}
	}
	scope, ok := value.(EnterpriseScope)
	if !ok {
		return EnterpriseScope{}
	}
	return scope
}

// EnterpriseScopeCarrier is implemented by request contexts that carry tenant scope.
type EnterpriseScopeCarrier interface {
	GetEnterpriseScope() EnterpriseScope
}

// GetEnterpriseScopeFromContext extracts scope without requiring every core.Context
// implementation to carry enterprise state (CLI and background jobs remain unchanged).
func GetEnterpriseScopeFromContext(c Context) EnterpriseScope {
	if c == nil {
		return EnterpriseScope{}
	}
	if carrier, ok := c.(EnterpriseScopeCarrier); ok {
		return carrier.GetEnterpriseScope()
	}
	return EnterpriseScope{}
}

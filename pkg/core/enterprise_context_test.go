package core

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestWebContextEnterpriseScopeRoundTrip(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx := WrapWebContext(c, nil)

	assert.Equal(t, EnterpriseScope{}, ctx.GetEnterpriseScope())
	scope := EnterpriseScope{EnterpriseId: 12, BookId: 34}
	ctx.SetEnterpriseScope(scope)
	assert.Equal(t, scope, ctx.GetEnterpriseScope())
	assert.True(t, scope.Valid())
	assert.False(t, EnterpriseScope{EnterpriseId: 0}.Valid())
}

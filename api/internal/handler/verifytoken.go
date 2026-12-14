package handler

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// VerifyToken POST /api/verifytoken
// API 서버를 거치지 않는 front 라우트(원격 명령·파일 전송)가 사용자 토큰을 검증할 때 쓰는 내부용 엔드포인트.
// 검증은 ProxyAuthMiddleware가 하며, 통과하면 본문 없이 204를 반환한다.
func VerifyToken(c echo.Context) error {
	return c.NoContent(http.StatusNoContent)
}

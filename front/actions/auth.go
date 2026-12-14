package actions

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/labstack/echo-contrib/session"
	"github.com/labstack/echo/v4"
)

func SessionInitializer(c echo.Context) error {
	req, err := http.NewRequest(c.Request().Method, ApiBaseHost.String()+c.Request().RequestURI, c.Request().Body)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{"error": err.Error()})
	}

	// Copy all headers from original request
	for key, values := range c.Request().Header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{"error": err.Error()})
	}
	defer resp.Body.Close()

	respBody, ioerr := io.ReadAll(resp.Body)
	if ioerr != nil {
		log.Println("Error CommonHttp reading response:", ioerr)
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{"error": ioerr.Error()})
	}

	var data map[string]interface{}
	jsonerr := json.Unmarshal(respBody, &data)
	if jsonerr != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{"error": jsonerr.Error()})
	}

	if resp.StatusCode != 200 {
		// Handle error response safely
		log.Printf("API returned status %d: %s", resp.StatusCode, string(respBody))
		if statusData, ok := data["status"].(map[string]interface{}); ok {
			if message, ok := statusData["message"].(string); ok {
				return c.JSON(resp.StatusCode, map[string]interface{}{"message": message})
			}
		}
		return c.JSON(resp.StatusCode, data)
	}

	// access_token과 refresh_token 추출 (MCIAM 직접 응답 또는 responseData 래퍼 모두 지원)
	var accessToken, refreshToken string
	if at, ok := data["access_token"].(string); ok {
		// MCIAM 직접 응답 형식: {access_token, refresh_token, ...}
		accessToken = at
		refreshToken, _ = data["refresh_token"].(string)
	} else if responseDataMap, ok := data["responseData"].(map[string]interface{}); ok {
		// API CommonResponse 래퍼 형식: {responseData: {access_token, ...}}
		accessToken, _ = responseDataMap["access_token"].(string)
		refreshToken, _ = responseDataMap["refresh_token"].(string)
	} else {
		log.Println("could not find access_token in response")
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{"error": "Invalid response format"})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"access_token":  accessToken,
		"refresh_token": refreshToken,
	})
}

func UserLogin(c echo.Context) error {
	// 로그인 페이지는 레이아웃 없이 렌더링
	return RenderWithoutLayout(c, http.StatusOK, "pages/auth/login.html", nil)
}

func UserLogout(c echo.Context) error {
	// Session clear
	sess, _ := session.Get("mc_web_console", c)
	sess.Options.MaxAge = -1
	sess.Save(c.Request(), c.Response())

	// 토큰 쿠키 삭제: 로그아웃 뒤 열려 있던 다른 탭이 남은 RefreshToken으로 다시 로그인되지 않도록
	for _, name := range []string{"Authorization", "RefreshToken"} {
		c.SetCookie(&http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(0, 0)})
	}

	// 로그아웃 페이지는 레이아웃 없이 렌더링
	return RenderWithoutLayout(c, http.StatusOK, "pages/auth/logout.html", nil)
}

func UserUnauthorized(c echo.Context) error {
	// Unauthorized 페이지는 레이아웃 없이 렌더링
	return RenderWithoutLayout(c, http.StatusOK, "pages/auth/unauthorized.html", nil)
}

// UserPending 승인은 됐지만 그룹·역할이 없어 볼 수 있는 메뉴가 없는 사용자 안내 화면
func UserPending(c echo.Context) error {
	return RenderWithoutLayout(c, http.StatusOK, "pages/auth/pending.html", nil)
}

func UserSignup(c echo.Context) error {
	return RenderWithoutLayout(c, http.StatusOK, "pages/auth/signup.html", nil)
}

func SignupProxy(c echo.Context) error {
	req, err := http.NewRequest(c.Request().Method, ApiBaseHost.String()+"/api/auth/signup", c.Request().Body)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{"error": err.Error()})
	}

	for key, values := range c.Request().Header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{"error": err.Error()})
	}
	defer resp.Body.Close()

	respBody, ioerr := io.ReadAll(resp.Body)
	if ioerr != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{"error": ioerr.Error()})
	}

	var data map[string]interface{}
	if jsonerr := json.Unmarshal(respBody, &data); jsonerr != nil {
		return c.JSON(http.StatusInternalServerError, map[string]interface{}{"error": jsonerr.Error()})
	}

	return c.JSON(resp.StatusCode, data)
}

package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/VanceMichael/rescuebridge-core/internal/domain"
	"github.com/VanceMichael/rescuebridge-core/internal/middleware"
)

type apiError struct {
	Error errorBody `json:"error"`
}

type errorBody struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := http.StatusInternalServerError, "internal_error", "服务暂时不可用"
	switch {
	case errors.Is(err, domain.ErrInvalid):
		status, code, message = http.StatusBadRequest, "invalid_request", "请求参数不正确"
	case errors.Is(err, domain.ErrUnauthorized), errors.Is(err, domain.ErrExpired):
		status, code, message = http.StatusUnauthorized, "unauthorized", "需要有效登录"
	case errors.Is(err, domain.ErrForbidden):
		status, code, message = http.StatusForbidden, "forbidden", "当前角色无权执行该操作"
	case errors.Is(err, domain.ErrNotFound):
		status, code, message = http.StatusNotFound, "not_found", "资源不存在"
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrVersion), errors.Is(err, domain.ErrIdempotency):
		status, code, message = http.StatusConflict, "conflict", "资源状态发生冲突"
	case errors.Is(err, domain.ErrUnavailable):
		status, code, message = http.StatusServiceUnavailable, "unavailable", "依赖服务暂时不可用"
	}
	writeJSON(w, status, apiError{Error: errorBody{Code: code, Message: message, RequestID: middleware.RequestID(r.Context())}})
}

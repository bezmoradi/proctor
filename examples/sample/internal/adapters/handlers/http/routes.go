package http

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/api"
	"github.com/bezmoradi/proctor/examples/sample/internal/core/shared"
	"github.com/bezmoradi/proctor/examples/sample/internal/core/user/domain"
	"github.com/bezmoradi/proctor/examples/sample/internal/core/user/ports"
)

type router struct {
	globalPrefix string
	service      ports.UserServiceInterface
	avatars      ports.AvatarSource
	logger       shared.Logger
}

func NewRouter(service ports.UserServiceInterface, avatars ports.AvatarSource, logger shared.Logger) (http.Handler, []string) {
	r := &router{
		globalPrefix: "/api/v1",
		service:      service,
		avatars:      avatars,
		logger:       logger,
	}
	engine := http.NewServeMux()
	patterns := []string{"/"}
	for pattern, handler := range r.userRoutes() {
		engine.HandleFunc(pattern, handler)
		patterns = append(patterns, pattern)
	}
	return engine, patterns
}

func (router router) fail(ctx context.Context, w http.ResponseWriter, operation string, err error) {
	router.logger.Error(ctx, operation+" failed", "error", err)
	router.respond(ctx, w, http.StatusInternalServerError, api.Response{Error: failureLabel(err)})
}

func (router router) respond(ctx context.Context, w http.ResponseWriter, status int, body api.Response) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		router.logger.Error(ctx, "writing the response failed", "status", status, "error", err)
	}
}

func failureLabel(err error) api.ErrorMessageType {
	if errors.Is(err, domain.ErrEventPublishFailed) {
		return api.EventPublishFailure
	}
	return api.DatabaseOperationFailure
}

func (router router) userRoutes() map[string]http.HandlerFunc {
	prefix := router.globalPrefix + "/users"

	return map[string]http.HandlerFunc{
		"GET " + prefix:              router.IndexHandler,
		"GET " + prefix + "/{id}":    router.ShowUserHandler,
		"POST " + prefix:             router.CreateUserHandler,
		"PUT " + prefix + "/{id}":    router.UpdateUserHandler,
		"DELETE " + prefix + "/{id}": router.DeleteUserHandler,
	}
}

func pathID(r *http.Request) string {
	return r.PathValue("id")
}

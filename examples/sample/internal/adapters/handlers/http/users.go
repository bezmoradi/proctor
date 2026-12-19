package http

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/bezmoradi/proctor/examples/sample/internal/adapters/api"
	"github.com/bezmoradi/proctor/examples/sample/internal/core/user/domain"
)

func (router router) CreateUserHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		status, label := api.DecodeFailure(err)
		router.respond(w, status, api.Response{Error: label})
		return
	}

	result, err := router.service.Create(r.Context(), body.Name)
	if domain.IsValidationError(err) {
		router.respond(w, http.StatusUnprocessableEntity, api.Response{Message: err.Error(), Error: api.ValidationFailure})
		return
	}
	if err != nil {
		router.fail(w, "create user", err)
		return
	}

	router.respond(w, http.StatusCreated, api.Response{Message: "Created user successfully", Data: result})
}

func (router router) DeleteUserHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	id := pathID(r)

	err := router.service.Delete(r.Context(), id)
	if errors.Is(err, domain.ErrUserNotFound) {
		router.respond(w, http.StatusNotFound, api.Response{Error: api.NotFoundError})
		return
	}
	if err != nil {
		router.fail(w, "delete user", err)
		return
	}

	router.respond(w, http.StatusOK, api.Response{Message: fmt.Sprintf("deleted user with ID of %v successfully", id)})
}

func (router router) IndexHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	limit, cursor := api.PageParams(r.URL.Query())

	result, err := router.service.Index(r.Context(), limit, cursor)
	if errors.Is(err, domain.ErrInvalidCursor) {
		router.respond(w, http.StatusBadRequest, api.Response{Error: api.InvalidCursor})
		return
	}
	if err != nil {
		router.fail(w, "list users", err)
		return
	}

	router.respond(w, http.StatusOK, api.Response{
		Message:    "Fetched users successfully",
		Data:       api.NewUsers(result.Items),
		NextCursor: result.NextCursor,
	})
}

func (router router) ShowUserHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	result, err := router.service.Show(r.Context(), pathID(r))
	if errors.Is(err, domain.ErrUserNotFound) {
		router.respond(w, http.StatusNotFound, api.Response{Error: api.NotFoundError})
		return
	}
	if err != nil {
		router.fail(w, "fetch user", err)
		return
	}

	user := api.NewUser(result)
	if avatar, err := router.avatars.URL(r.Context(), result.ID); err != nil {
		router.logger.Warn("avatar unavailable", "user", result.ID, "error", err)
	} else {
		user.AvatarURL = &avatar
	}
	router.respond(w, http.StatusOK, api.Response{Message: "Fetched user successfully", Data: user})
}

func (router router) UpdateUserHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		status, label := api.DecodeFailure(err)
		router.respond(w, status, api.Response{Error: label})
		return
	}

	user, err := router.service.Update(r.Context(), pathID(r), body.Name)
	if domain.IsValidationError(err) {
		router.respond(w, http.StatusUnprocessableEntity, api.Response{Message: err.Error(), Error: api.ValidationFailure})
		return
	}
	if errors.Is(err, domain.ErrUserNotFound) {
		router.respond(w, http.StatusNotFound, api.Response{Error: api.NotFoundError})
		return
	}
	if err != nil {
		router.fail(w, "update user", err)
		return
	}

	router.respond(w, http.StatusOK, api.Response{Message: "User updated successfully", Data: api.NewUser(user)})
}

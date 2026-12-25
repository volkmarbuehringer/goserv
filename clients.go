package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

type Client struct {
	ID         int32  `json:"id"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	Role       string `json:"role"`
	Status     string `json:"status"`
	Registered int64  `json:"registered"`
}

type clientInput struct {
	Name          string `json:"name"`
	Email         string `json:"email"`
	Role          string `json:"role"`
	Status        string `json:"status"`
	Registered    int64  `json:"registered"`
	registeredSet bool
}

// UnmarshalJSON records whether registered was explicitly present so
// setDefaults can distinguish an omitted value from an explicit zero.
func (in *clientInput) UnmarshalJSON(data []byte) error {
	type clientInputAlias clientInput
	var aux struct {
		*clientInputAlias
		Registered *json.RawMessage `json:"registered"`
	}
	aux.clientInputAlias = (*clientInputAlias)(in)

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&aux); err != nil {
		return err
	}

	if aux.Registered != nil && string(*aux.Registered) != "null" {
		var registered int64
		if err := json.Unmarshal(*aux.Registered, &registered); err != nil {
			return err
		}
		in.Registered = registered
		in.registeredSet = true
	} else {
		in.registeredSet = false
	}

	return nil
}

func (in *clientInput) setDefaults() {
	in.Name = strings.TrimSpace(in.Name)
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	in.Role = strings.TrimSpace(in.Role)
	in.Status = strings.TrimSpace(in.Status)

	if in.Role == "" {
		in.Role = "Viewer"
	}
	if in.Status == "" {
		in.Status = "Active"
	}
	if in.Registered == 0 && !in.registeredSet {
		in.Registered = time.Now().UnixMilli()
	}
}

func containsNUL(value string) bool {
	return strings.IndexByte(value, 0) >= 0
}

func (in clientInput) validate() error {
	switch {
	case in.Name == "":
		return errors.New("name is required")
	case utf8.RuneCountInString(in.Name) > 200:
		return errors.New("name must be at most 200 characters")
	case containsNUL(in.Name):
		return errors.New("name must not contain NUL characters")
	case in.Email == "":
		return errors.New("email is required")
	case utf8.RuneCountInString(in.Email) > 320:
		return errors.New("email must be at most 320 characters")
	case containsNUL(in.Email):
		return errors.New("email must not contain NUL characters")
	case !strings.Contains(in.Email, "@"):
		return errors.New("email must contain @")
	case in.Role == "":
		return errors.New("role is required")
	case utf8.RuneCountInString(in.Role) > 50:
		return errors.New("role must be at most 50 characters")
	case containsNUL(in.Role):
		return errors.New("role must not contain NUL characters")
	case in.Status == "":
		return errors.New("status is required")
	case utf8.RuneCountInString(in.Status) > 50:
		return errors.New("status must be at most 50 characters")
	case containsNUL(in.Status):
		return errors.New("status must not contain NUL characters")
	case in.Registered <= 0:
		return errors.New("registered must be a positive Unix timestamp in milliseconds")
	default:
		return nil
	}
}

func (a *App) handleListClients(w http.ResponseWriter, r *http.Request) {
	params := parseClientListParams(r)

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	clients, total, err := a.clients.List(ctx, params)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, clientListResponse{
		Clients:    clients,
		Pagination: newPaginationMeta(params.Page, params.PageSize, total),
		Sort: sortMetadata{
			Field: params.SortField,
			Order: params.SortOrder,
		},
		Filters: filtersMetadata{
			Filter: params.Filter,
			Status: params.StatusDisplay,
		},
	})
}

func (a *App) handleGetClient(w http.ResponseWriter, r *http.Request) {
	id, err := parseClientID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	client, err := a.clients.Get(ctx, id)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, client)
}

func (a *App) handleCreateClient(w http.ResponseWriter, r *http.Request) {
	var input clientInput
	if err := decodeJSON(w, r, &input); err != nil {
		writeDecodeError(w, err)
		return
	}

	input.setDefaults()
	if err := input.validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	client, err := a.clients.Create(ctx, input)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}

	w.Header().Set("Location", fmt.Sprintf("/clients/%d", client.ID))
	writeJSON(w, http.StatusCreated, client)
}

func (a *App) handleUpdateClient(w http.ResponseWriter, r *http.Request) {
	id, err := parseClientID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var input clientInput
	if err := decodeJSON(w, r, &input); err != nil {
		writeDecodeError(w, err)
		return
	}

	input.setDefaults()
	if err := input.validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	client, err := a.clients.Update(ctx, id, input)
	if err != nil {
		a.writeServiceError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, client)
}

func (a *App) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	id, err := parseClientID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	err = a.clients.Delete(ctx, id)
	if err != nil {
		if errors.Is(err, ErrClientForeignKey) {
			writeError(w, http.StatusConflict, "client is referenced by other records")
			return
		}
		a.writeServiceError(w, r, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

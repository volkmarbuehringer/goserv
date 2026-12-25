package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const (
	bulkClientsPath    = "/clients/bulk"
	maxBulkClients     = 100
	bulkRequestTimeout = 20 * time.Second
)

type bulkUpsertRequest struct {
	Clients []clientInput `json:"clients"`
}

type bulkUpsertResponse struct {
	Clients  []Client `json:"clients"`
	Upserted int      `json:"upserted"`
}

func (a *App) handleBulkUpsertClients(w http.ResponseWriter, r *http.Request) {
	var request bulkUpsertRequest
	if err := decodeJSON(w, r, &request); err != nil {
		writeDecodeError(w, err)
		return
	}

	clients, err := prepareBulkClients(request.Clients)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), bulkRequestTimeout)
	defer cancel()

	upsertedClients, err := a.clients.UpsertMany(ctx, clients)
	if err != nil {
		if errors.Is(err, ErrDuplicateClient) {
			writeError(w, http.StatusConflict, "client email already exists")
			return
		}
		a.writeServiceError(w, r, err)
		return
	}

	writeJSON(w, http.StatusOK, bulkUpsertResponse{
		Clients:  upsertedClients,
		Upserted: len(upsertedClients),
	})
}

func prepareBulkClients(inputs []clientInput) ([]clientInput, error) {
	if len(inputs) == 0 {
		return nil, errors.New("clients must contain at least one item")
	}
	if len(inputs) > maxBulkClients {
		return nil, fmt.Errorf("clients must contain at most %d items", maxBulkClients)
	}

	prepared := make([]clientInput, len(inputs))
	seenEmails := make(map[string]int, len(inputs))

	for i := range inputs {
		prepared[i] = inputs[i]
		prepared[i].setDefaults()

		if err := prepared[i].validate(); err != nil {
			return nil, fmt.Errorf("clients[%d]: %w", i, err)
		}
		if firstIndex, exists := seenEmails[prepared[i].Email]; exists {
			return nil, fmt.Errorf(
				"clients[%d] duplicates email from clients[%d]",
				i,
				firstIndex,
			)
		}
		seenEmails[prepared[i].Email] = i
	}

	return prepared, nil
}

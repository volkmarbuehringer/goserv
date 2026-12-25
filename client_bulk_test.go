package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestPrepareBulkClients(t *testing.T) {
	t.Run("valid inputs are normalized and defaulted", func(t *testing.T) {
		inputs := []clientInput{
			{Name: "  Bulk Alpha  ", Email: "  alpha@example.com  "},
			{
				Name:       "Bulk Bravo",
				Email:      "bravo@example.com",
				Role:       "Admin",
				Status:     "Inactive",
				Registered: 42,
			},
		}

		got, err := prepareBulkClients(inputs)
		if err != nil {
			t.Fatalf("prepareBulkClients() error = %v", err)
		}
		if len(got) != 2 {
			t.Fatalf("got %d clients, want 2", len(got))
		}
		if got[0].Name != "Bulk Alpha" || got[0].Email != "alpha@example.com" {
			t.Errorf("first client was not trimmed: %+v", got[0])
		}
		if got[0].Role != "Viewer" || got[0].Status != "Active" {
			t.Errorf("first client defaults = role %q status %q", got[0].Role, got[0].Status)
		}
		if got[0].Registered <= 0 {
			t.Errorf("first client registered = %d, want positive default", got[0].Registered)
		}
		if got[1].Registered != 42 {
			t.Errorf("second client registered = %d, want 42", got[1].Registered)
		}
	})

	t.Run("empty list is rejected", func(t *testing.T) {
		_, err := prepareBulkClients(nil)
		if err == nil {
			t.Fatal("prepareBulkClients() error = nil, want error")
		}
	})

	t.Run("maximum list is accepted", func(t *testing.T) {
		inputs := make([]clientInput, maxBulkClients)
		for i := range inputs {
			inputs[i] = clientInput{
				Name:  fmt.Sprintf("Bulk %d", i),
				Email: fmt.Sprintf("bulk-%d@example.com", i),
			}
		}
		if _, err := prepareBulkClients(inputs); err != nil {
			t.Fatalf("prepareBulkClients() error = %v", err)
		}
	})

	t.Run("list above maximum is rejected", func(t *testing.T) {
		inputs := make([]clientInput, maxBulkClients+1)
		for i := range inputs {
			inputs[i] = clientInput{
				Name:  fmt.Sprintf("Bulk %d", i),
				Email: fmt.Sprintf("bulk-%d@example.com", i),
			}
		}
		_, err := prepareBulkClients(inputs)
		if err == nil {
			t.Fatal("prepareBulkClients() error = nil, want error")
		}
	})

	t.Run("invalid item reports its index", func(t *testing.T) {
		inputs := []clientInput{
			{Name: "Valid", Email: "valid@example.com"},
			{Name: "", Email: "invalid@example.com"},
		}
		_, err := prepareBulkClients(inputs)
		if err == nil {
			t.Fatal("prepareBulkClients() error = nil, want error")
		}
		if !strings.Contains(err.Error(), "clients[1]") {
			t.Errorf("error = %q, want clients[1]", err)
		}
	})

	t.Run("duplicate emails in one request are rejected", func(t *testing.T) {
		inputs := []clientInput{
			{Name: "First", Email: "duplicate@example.com"},
			{Name: "Second", Email: "duplicate@example.com"},
		}
		_, err := prepareBulkClients(inputs)
		if err == nil {
			t.Fatal("prepareBulkClients() error = nil, want error")
		}
		if !strings.Contains(err.Error(), "duplicates email") {
			t.Errorf("error = %q, want duplicate email error", err)
		}
	})

	t.Run("case variants of duplicate emails are rejected", func(t *testing.T) {
		inputs := []clientInput{
			{Name: "First", Email: "Duplicate@Example.com"},
			{Name: "Second", Email: "duplicate@example.com"},
		}
		_, err := prepareBulkClients(inputs)
		if err == nil {
			t.Fatal("prepareBulkClients() error = nil, want error")
		}
		if !strings.Contains(err.Error(), "duplicates email") {
			t.Errorf("error = %q, want duplicate email error", err)
		}
	})
}

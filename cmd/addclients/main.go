// Command addclients creates clients through the goserv HTTP API.
//
// Start the webservice first, then run:
//
// go run ./cmd/addclients -count 100 -parallel 8
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"
)

type createClientRequest struct {
	Name       string `json:"name"`
	Email      string `json:"email"`
	Role       string `json:"role"`
	Status     string `json:"status"`
	Registered int64  `json:"registered"`
}

type requestResult struct {
	index int
	err   error
}

func main() {
	os.Exit(run())
}

func run() int {
	defaultURL := os.Getenv("SERVICE_URL")
	if defaultURL == "" {
		defaultURL = "http://127.0.0.1:8080"
	}

	serviceURL := flag.String("url", defaultURL, "webservice base URL (defaults to SERVICE_URL)")
	count := flag.Int("count", 10, "number of clients to create")
	parallel := flag.Int("parallel", 4, "maximum number of concurrent POST requests")
	requestTimeout := flag.Duration("timeout", 15*time.Second, "timeout for each HTTP request")
	namePrefix := flag.String("prefix", "Load Test Client", "prefix for generated client names")

	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [options]\n\n", os.Args[0])
		flag.PrintDefaults()
		fmt.Fprintln(flag.CommandLine.Output(), "\nExample:\n  go run ./cmd/addclients -count 100 -parallel 8")
	}
	flag.Parse()

	if *count < 1 {
		fmt.Fprintln(os.Stderr, "-count must be at least 1")
		return 2
	}
	if *parallel < 1 {
		fmt.Fprintln(os.Stderr, "-parallel must be at least 1")
		return 2
	}
	if *requestTimeout <= 0 {
		fmt.Fprintln(os.Stderr, "-timeout must be greater than zero")
		return 2
	}

	baseURL := strings.TrimRight(strings.TrimSpace(*serviceURL), "/")
	parsedURL, err := url.Parse(baseURL)
	if err != nil || parsedURL.Host == "" || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") {
		fmt.Fprintf(os.Stderr, "invalid service URL %q: expected an http(s) URL\n", *serviceURL)
		return 2
	}
	endpoint := baseURL + "/clients"

	workers := *parallel
	if workers > *count {
		workers = *count
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	httpClient := &http.Client{Timeout: *requestTimeout}
	runID := time.Now().UnixNano()
	jobs := make(chan int)
	results := make(chan requestResult, workers)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for index := range jobs {
				err := createClient(ctx, httpClient, endpoint, *namePrefix, runID, index)
				results <- requestResult{index: index, err: err}
			}
		}()
	}

	go func() {
		defer close(jobs)
		for i := 1; i <= *count; i++ {
			select {
			case jobs <- i:
			case <-ctx.Done():
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	fmt.Printf("Creating %d client(s) at %s with %d parallel worker(s)...\n", *count, endpoint, workers)
	start := time.Now()

	created := 0
	failed := 0
	dispatched := 0
	for result := range results {
		dispatched++
		if result.err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "request %d failed: %v\n", result.index, result.err)
			continue
		}
		created++
	}

	elapsed := time.Since(start)
	rate := 0.0
	if elapsed > 0 {
		rate = float64(dispatched) / elapsed.Seconds()
	}

	fmt.Printf("Finished in %s: %d created, %d failed, %d dispatched, %d requested (%.1f requests/sec)\n",
		elapsed.Round(time.Millisecond), created, failed, dispatched, *count, rate)

	if failed > 0 {
		return 1
	}
	if dispatched != *count {
		fmt.Fprintf(os.Stderr, "only %d of %d requests were dispatched; interrupted?\n", dispatched, *count)
		return 1
	}
	return 0
}

func createClient(ctx context.Context, client *http.Client, endpoint, namePrefix string, runID int64, index int) error {
	payload := createClientRequest{
		Name:       fmt.Sprintf("%s %d-%d", namePrefix, runID, index),
		Email:      fmt.Sprintf("addclients-%d-%d@example.invalid", runID, index),
		Role:       "Viewer",
		Status:     "Active",
		Registered: time.Now().UnixMilli(),
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("POST %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusCreated {
		return fmt.Errorf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}

	return nil
}

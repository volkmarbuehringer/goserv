// Command bulkimport creates clients through the goserv bulk upsert API.
//
// count is the number of bulk HTTP requests.
// batchsize is the number of clients in each request.
// parallel is the maximum number of concurrent requests.
//
// Example: -count 100 -batchsize 100 -parallel 4 sends 100 requests and
// upserts 10,000 clients.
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

const maxBatchSize = 100

type bulkClientInput struct {
	Name       string `json:"name"`
	Email      string `json:"email"`
	Role       string `json:"role"`
	Status     string `json:"status"`
	Registered int64  `json:"registered"`
}

type bulkRequest struct {
	Clients []bulkClientInput `json:"clients"`
}

type bulkResponse struct {
	Upserted int `json:"upserted"`
}

type requestResult struct {
	requestIndex int
	upserted     int
	err          error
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
	count := flag.Int("count", 10, "number of bulk POST requests")
	batchSize := flag.Int("batchsize", 10, "clients per bulk request (1-100)")
	parallel := flag.Int("parallel", 4, "maximum number of concurrent bulk requests")
	requestTimeout := flag.Duration("timeout", 30*time.Second, "timeout for each HTTP request")
	namePrefix := flag.String("prefix", "Bulk Import Client", "prefix for generated client names")

	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [options]\n\n", os.Args[0])
		flag.PrintDefaults()
		fmt.Fprintln(flag.CommandLine.Output(), "\nExample:")
		fmt.Fprintln(flag.CommandLine.Output(), "  go run ./cmd/bulkimport -count 100 -batchsize 100 -parallel 4")
		fmt.Fprintln(flag.CommandLine.Output(), "  Total clients: count * batchsize = 10,000")
	}
	flag.Parse()

	if *count < 1 {
		fmt.Fprintln(os.Stderr, "-count must be at least 1")
		return 2
	}
	if *batchSize < 1 {
		fmt.Fprintln(os.Stderr, "-batchsize must be at least 1")
		return 2
	}
	if *batchSize > maxBatchSize {
		fmt.Fprintf(os.Stderr, "-batchsize must be at most %d\n", maxBatchSize)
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
	endpoint := baseURL + "/clients/bulk"

	workers := *parallel
	if workers > *count {
		workers = *count
	}
	totalClients := int64(*count) * int64(*batchSize)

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
			for requestIndex := range jobs {
				upserted, err := sendBulkRequest(
					ctx,
					httpClient,
					endpoint,
					*namePrefix,
					runID,
					requestIndex,
					*batchSize,
				)
				results <- requestResult{
					requestIndex: requestIndex,
					upserted:     upserted,
					err:          err,
				}
			}
		}()
	}

	go func() {
		defer close(jobs)
		for requestIndex := 1; requestIndex <= *count; requestIndex++ {
			select {
			case jobs <- requestIndex:
			case <-ctx.Done():
				return
			}
		}
	}()

	go func() {
		wg.Wait()
		close(results)
	}()

	fmt.Printf("Run ID: %d\n", runID)
	fmt.Printf(
		"Sending %d bulk request(s) of %d client(s) each (%d clients total) to %s with %d parallel worker(s)...\n",
		*count,
		*batchSize,
		totalClients,
		endpoint,
		workers,
	)
	start := time.Now()

	succeeded := 0
	failed := 0
	dispatched := 0
	upserted := 0
	for result := range results {
		dispatched++
		if result.err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "bulk request %d failed: %v\n", result.requestIndex, result.err)
			continue
		}
		succeeded++
		upserted += result.upserted
	}

	elapsed := time.Since(start)
	rate := 0.0
	if elapsed > 0 {
		rate = float64(dispatched) / elapsed.Seconds()
	}

	fmt.Printf(
		"Finished in %s: %d/%d requests succeeded, %d clients upserted, %d failed, %d dispatched (%.1f requests/sec)\n",
		elapsed.Round(time.Millisecond),
		succeeded,
		*count,
		upserted,
		failed,
		dispatched,
		rate,
	)

	if failed > 0 {
		return 1
	}
	if dispatched != *count {
		fmt.Fprintf(os.Stderr, "only %d of %d requests were dispatched; interrupted?\n", dispatched, *count)
		return 1
	}
	if int64(upserted) != totalClients {
		fmt.Fprintf(os.Stderr, "server reported %d upserted clients, want %d\n", upserted, totalClients)
		return 1
	}
	return 0
}

func sendBulkRequest(
	ctx context.Context,
	client *http.Client,
	endpoint, namePrefix string,
	runID int64,
	requestIndex, batchSize int,
) (int, error) {
	clients := make([]bulkClientInput, batchSize)
	registered := time.Now().UnixMilli()

	for i := 0; i < batchSize; i++ {
		clients[i] = bulkClientInput{
			Name:       fmt.Sprintf("%s %d-%d-%d", namePrefix, runID, requestIndex, i+1),
			Email:      fmt.Sprintf("bulkimport-%d-%d-%d@example.invalid", runID, requestIndex, i+1),
			Role:       "Viewer",
			Status:     "Active",
			Registered: registered,
		}
	}

	body, err := json.Marshal(bulkRequest{Clients: clients})
	if err != nil {
		return 0, fmt.Errorf("encode request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("POST %s: %w", endpoint, err)
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(responseBody)))
	}

	var result bulkResponse
	if err := json.Unmarshal(responseBody, &result); err != nil {
		return 0, fmt.Errorf("decode response: %w", err)
	}
	if result.Upserted != batchSize {
		return result.Upserted, fmt.Errorf("server reported %d upserted clients, want %d", result.Upserted, batchSize)
	}

	return result.Upserted, nil
}

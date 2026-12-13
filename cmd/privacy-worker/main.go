// privacy-worker is launched by the desktop with local model/cache paths only.
// Request content and panic/exception payloads must never reach stderr or disk.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"unicode/utf8"

	"wingsh/internal/guardmodel"
)

type response struct {
	Ready bool               `json:"ready,omitempty"`
	Error string             `json:"error,omitempty"`
	Spans *[]guardmodel.Span `json:"spans,omitempty"`
	guardmodel.Backend
}

func serve(input io.Reader, output io.Writer, model *guardmodel.Model) error {
	enc := json.NewEncoder(output)
	if err := enc.Encode(response{Ready: true, Backend: model.Backend()}); err != nil {
		return err
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 4<<20)
	for scanner.Scan() {
		var req struct {
			Ping bool    `json:"ping"`
			Text *string `json:"text"`
		}
		var result response
		if !utf8.Valid(scanner.Bytes()) || json.Unmarshal(scanner.Bytes(), &req) != nil || (req.Text == nil && !req.Ping) || (req.Text != nil && req.Ping) {
			result.Error = "INVALID_INPUT"
		} else if req.Ping {
			result.Ready = true
		} else {
			spans, err := model.Detect(context.Background(), *req.Text)
			if err != nil {
				result.Error = "MODEL_UNAVAILABLE"
			} else {
				result.Spans = &spans
			}
		}
		result.Backend = model.Backend()
		if err := enc.Encode(result); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func run() int {
	flags := flag.NewFlagSet("privacy-worker", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	modelDir := flags.String("model", "", "local model directory")
	cacheDir := flags.String("cache", "", "local compilation cache")
	cpu := flags.Bool("cpu", false, "evaluate the CPU backend")
	if flags.Parse(os.Args[1:]) != nil || *modelDir == "" || *cacheDir == "" || flags.NArg() != 0 {
		return 2
	}
	model, err := guardmodel.Open(*modelDir, *cacheDir, *cpu)
	if err != nil {
		fmt.Fprintln(os.Stdout, `{"error":"MODEL_UNAVAILABLE"}`)
		return 1
	}
	defer model.Close()
	if serve(os.Stdin, os.Stdout, model) != nil {
		return 1
	}
	return 0
}

func main() {
	defer func() {
		if recover() != nil {
			fmt.Fprintln(os.Stdout, `{"error":"MODEL_UNAVAILABLE"}`)
			os.Exit(1)
		}
	}()
	os.Exit(run())
}

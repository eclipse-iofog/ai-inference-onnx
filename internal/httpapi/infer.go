package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/eclipse-iofog/ai-inference-onnx/internal/batch"
)

const (
	headerContentLength = "Inference-Header-Content-Length"
	payloadTooLarge     = "request body is larger than the payload limit"
	// bodyStep is how many bytes are reserved at a time for a body that does not state its length.
	bodyStep = int64(1 << 20)

	headerLengthInvalid = "Inference-Header-Content-Length must be a non-negative integer"
)

// Runner submits one decoded infer request to the queue of a model version.
// version is the version that serves the call.
type Runner interface {
	Run(ctx context.Context, name, version string, req *batch.Request) (*batch.Reply, error)
}

// InferConfig is the infer route.
type InferConfig struct {
	// Catalog is the model snapshot used to choose a version and decode the body.
	// A nil catalog keeps the catalog already registered.
	Catalog Catalog
	// Runner queues the decoded request. A nil runner reports that the model was not found.
	Runner Runner
	// MaxPayloadBytes is the largest infer body that is read.
	// A larger body is rejected and is not submitted.
	MaxPayloadBytes int
	// Budget counts the bytes of every request that is being served. A request that does not fit is 503.
	// Nil has no limit.
	Budget *batch.Budget
	// Logger records infer outcomes. A nil logger records nothing.
	// Success is debug. A rejected caller is warn. A run that did not finish is error.
	// The line names the transport, model, version, request id, status, and duration.
	// It does not include the tensor body or the caller's credential.
	Logger *slog.Logger
}

// RegisterInfer serves POST infer for a model and for one version of a model.
func (s *Server) RegisterInfer(cfg InferConfig) {
	if s == nil {
		return
	}
	if cfg.Catalog != nil {
		s.catalog = cfg.Catalog
	}
	s.runner = cfg.Runner
	s.payload = cfg.MaxPayloadBytes
	s.budget = cfg.Budget
	s.logger = cfg.Logger
	s.mux.HandleFunc("/v2/models/{name}/infer", s.handleInfer)
	s.mux.HandleFunc("/v2/models/{name}/versions/{version}/infer", s.handleInfer)
}

func (s *Server) handleInfer(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	name, requested := modelRef(r.URL.Path)
	if !requireMethod(w, r, http.MethodPost) {
		s.logMethod(r.Context(), name, requested, started)
		return
	}
	dir, chosen, err := batch.Select(s.directories(), name, requested)
	logged := requested
	if err == nil {
		logged = chosen.Version
	}
	if err != nil {
		batch.NoteFailure(s.runner, dir.Name, chosen.Version, err)
		s.logInfer(r.Context(), name, logged, "", started, err)
		writeStatus(w, err)
		return
	}
	hold := s.budget.Hold()
	defer hold.Release()
	body, err := readPayload(w, r, s.payload, hold)
	if errors.Is(err, batch.ErrBusy) {
		discardPayload(w, r, s.payload)
	}
	if err != nil {
		batch.NoteFailure(s.runner, dir.Name, chosen.Version, err)
		s.logInfer(r.Context(), name, logged, "", started, err)
		writeStatus(w, err)
		return
	}
	header, err := inferenceHeaderLength(r)
	if err != nil {
		batch.NoteFailure(s.runner, dir.Name, chosen.Version, err)
		s.logInfer(r.Context(), name, logged, "", started, err)
		writeStatus(w, err)
		return
	}
	req, err := batch.DecodeHeld(chosen.Signature, body, header, hold)
	if err != nil {
		batch.NoteFailure(s.runner, dir.Name, chosen.Version, err)
		s.logInfer(r.Context(), name, logged, "", started, err)
		writeStatus(w, err)
		return
	}
	reply, err := s.run(r.Context(), dir.Name, chosen.Version, req)
	if reply != nil {
		defer reply.Release()
	}
	if err != nil {
		s.logInfer(r.Context(), name, logged, req.ID, started, err)
		writeStatus(w, err)
		return
	}
	outputs, err := responseOutputs(req, reply)
	if err != nil {
		s.logInfer(r.Context(), name, logged, req.ID, started, err)
		writeStatus(w, err)
		return
	}
	encoded, err := batch.EncodeHTTP(batch.Response{
		ModelName:    dir.Name,
		ModelVersion: chosen.Version,
		ID:           req.ID,
		Outputs:      outputs,
	})
	if err != nil {
		s.logInfer(r.Context(), name, logged, req.ID, started, err)
		writeStatus(w, err)
		return
	}
	s.logInfer(r.Context(), name, logged, req.ID, started, nil)
	writeInfer(w, encoded)
}

func (s *Server) run(ctx context.Context, name, version string, req *batch.Request) (*batch.Reply, error) {
	if s == nil || s.runner == nil {
		return nil, batch.NotFound(fmt.Sprintf("model %q was not found", name))
	}
	return s.runner.Run(ctx, name, version, req)
}

func responseOutputs(req *batch.Request, reply *batch.Reply) ([]batch.ResponseOutput, error) {
	if reply == nil {
		return nil, errors.New("model returned no outputs")
	}
	byName := make(map[string]batch.Tensor, len(reply.Outputs))
	for _, out := range reply.Outputs {
		byName[out.Name] = out
	}
	outputs := make([]batch.ResponseOutput, len(req.Outputs))
	for i, want := range req.Outputs {
		got, ok := byName[want.Name]
		if !ok {
			return nil, fmt.Errorf("output %q was not produced", want.Name)
		}
		shape := got.Shape
		if shape == nil {
			shape = []int64{}
		}
		outputs[i] = batch.ResponseOutput{
			Tensor: batch.Tensor{
				Name:     want.Name,
				Datatype: want.Datatype,
				Shape:    shape,
				Data:     got.Data,
			},
			Binary: want.Binary,
		}
	}
	return outputs, nil
}

// readPayload reads the body and reserves its bytes in hold before they are read.
// A body that states its length is refused before the first byte when it does not fit.
func readPayload(w http.ResponseWriter, r *http.Request, ceiling int, hold *batch.Hold) ([]byte, error) {
	limit := int64(max(ceiling, 0))
	if r.ContentLength > limit {
		return nil, &batch.InvalidError{Reason: payloadTooLarge}
	}
	size := r.ContentLength
	if size < 0 {
		size = min(bodyStep, limit)
	}
	if err := hold.Grow(size); err != nil {
		return nil, err
	}
	body := make([]byte, 0, size)
	in := timedBody{body: r.Body, conn: http.NewResponseController(w), started: time.Now()}
	for {
		if len(body) == cap(body) {
			if r.ContentLength >= 0 {
				in.done()
				return body, nil
			}
			// One byte past the limit is enough to know that the body is too large.
			more := min(int64(cap(body))+max(bodyStep, int64(cap(body))/4), limit+1)
			if int64(len(body)) > limit {
				return nil, &batch.InvalidError{Reason: payloadTooLarge}
			}
			if err := hold.Grow(more); err != nil {
				return nil, err
			}
			body = append(make([]byte, 0, more), body...)
		}
		n, err := in.Read(body[len(body):cap(body)])
		body = body[:len(body)+n]
		if err == nil {
			continue
		}
		if errors.Is(err, io.EOF) {
			if int64(len(body)) > limit {
				return nil, &batch.InvalidError{Reason: payloadTooLarge}
			}
			in.done()
			return body, nil
		}
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return nil, batch.ErrSlowBody
		}
		if cerr := r.Context().Err(); cerr != nil {
			return nil, cerr
		}
		return nil, fmt.Errorf("read infer body: %w", err)
	}
}

// discardPayload reads the rest of a refused body and keeps none of it.
// Many clients write the whole body before they read the answer, and would see a closed connection instead of the 503.
// A client that asks before it sends the body gets the answer at once.
func discardPayload(w http.ResponseWriter, r *http.Request, ceiling int) {
	if r.Header.Get("Expect") != "" {
		return
	}
	in := timedBody{body: r.Body, conn: http.NewResponseController(w), started: time.Now()}
	if _, err := io.Copy(io.Discard, io.LimitReader(&in, int64(max(ceiling, 0)))); err == nil {
		in.done()
	}
}

// timedBody reads a request body and moves the connection's read deadline as bytes arrive.
type timedBody struct {
	body     io.Reader
	conn     *http.ResponseController
	started  time.Time
	received int64
}

// deadline is when the next bytes must have arrived. A body may not pause for longer than batch.BodyGrace,
// and it may not take longer in total than batch.BodyTime allows for the bytes received so far.
func (b *timedBody) deadline(now time.Time) time.Time {
	total := b.started.Add(batch.BodyTime(b.received))
	if pause := now.Add(batch.BodyGrace); pause.Before(total) {
		return pause
	}
	return total
}

// Read sets the deadline and then reads.
func (b *timedBody) Read(p []byte) (int, error) {
	// A connection without deadlines is read without one.
	_ = b.conn.SetReadDeadline(b.deadline(time.Now()))
	n, err := b.body.Read(p)
	b.received += int64(n)
	return n, err
}

// done removes the deadline of a body that has arrived, so a long run does not lose its connection.
// After a failed read the deadline stays, and the server does not wait for the rest of the body.
func (b *timedBody) done() {
	_ = b.conn.SetReadDeadline(time.Time{})
}

func inferenceHeaderLength(r *http.Request) (int64, error) {
	raw := r.Header.Get(headerContentLength)
	if raw == "" {
		return batch.NoHeaderLength, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0, &batch.InvalidError{Reason: headerLengthInvalid}
	}
	return n, nil
}

func writeInfer(w http.ResponseWriter, encoded batch.Encoded) {
	if encoded.Binary {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set(headerContentLength, strconv.Itoa(encoded.HeaderLength))
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(encoded.Body)))
	// The caller must take the reply in time, because the bytes of its request are held until then.
	conn := http.NewResponseController(w)
	_ = conn.SetWriteDeadline(time.Now().Add(batch.BodyTime(int64(len(encoded.Body)))))
	defer func() { _ = conn.SetWriteDeadline(time.Time{}) }()
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(encoded.Body); err != nil {
		return
	}
	_ = conn.Flush()
}

func (s *Server) logInfer(ctx context.Context, name, version, id string, started time.Time, err error) {
	if s == nil {
		return
	}
	batch.LogInfer(ctx, s.logger, "http", name, version, id, started, err)
}

func (s *Server) logMethod(ctx context.Context, name, version string, started time.Time) {
	if s == nil {
		return
	}
	batch.LogInferResult(ctx, s.logger, "http", name, version, "", started, batch.MethodNotAllowed())
}

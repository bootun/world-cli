package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bootun/world-cli/internal/version"
)

const HeaderCLIVersion = "X-World-CLI-Version"

// Int64 encodes 64-bit integers as decimal strings in JSON and accepts either
// JSON strings or numbers when decoding.
type Int64 int64

func (v Int64) MarshalJSON() ([]byte, error) {
	return json.Marshal(strconv.FormatInt(int64(v), 10))
}

func (v *Int64) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*v = 0
		return nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		if s == "" {
			*v = 0
			return nil
		}
		parsed, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		*v = Int64(parsed)
		return nil
	}
	parsed, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return err
	}
	*v = Int64(parsed)
	return nil
}

type APIError struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Code != "" && e.Message != "" {
		return fmt.Sprintf("%s: %s (HTTP %d)", e.Code, e.Message, e.HTTPStatus)
	}
	if e.Message != "" {
		return fmt.Sprintf("%s (HTTP %d)", e.Message, e.HTTPStatus)
	}
	return fmt.Sprintf("HTTP %d", e.HTTPStatus)
}

type WriteMemoryRequest struct {
	Text           string         `json:"text"`
	OccurredAtMs   *Int64         `json:"occurredAtMs,omitempty"`
	Source         string         `json:"source,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	Timezone       string         `json:"timezone,omitempty"`
	IdempotencyKey string         `json:"-"`
}

type WriteMemoryResponse struct {
	EventID      string `json:"eventId,omitempty"`
	Deduplicated bool   `json:"deduplicated"`
}

type RetractMemoryRequest struct {
	EventID        string `json:"-"`
	Reason         string `json:"reason,omitempty"`
	RedactText     bool   `json:"redactText,omitempty"`
	IdempotencyKey string `json:"-"`
}

type RetractMemoryResponse struct {
	EventID      string `json:"eventId"`
	Status       string `json:"status"`
	Deduplicated bool   `json:"deduplicated"`
}

type SupersedeMemoryRequest struct {
	EventID        string `json:"-"`
	Text           string `json:"text"`
	OccurredAtMs   *Int64 `json:"occurredAtMs,omitempty"`
	Timezone       string `json:"timezone,omitempty"`
	Reason         string `json:"reason,omitempty"`
	RedactOldText  bool   `json:"redactOldText,omitempty"`
	IdempotencyKey string `json:"-"`
}

type SupersedeMemoryResponse struct {
	OldEventID   string `json:"oldEventId"`
	NewEventID   string `json:"newEventId"`
	Deduplicated bool   `json:"deduplicated"`
}

type MergeEntitiesRequest struct {
	TargetEntityID string `json:"-"`
	SourceEntityID string `json:"sourceEntityId"`
	Reason         string `json:"reason,omitempty"`
	IdempotencyKey string `json:"-"`
}

type MergeEntitiesResponse struct {
	TargetEntityID string `json:"targetEntityId"`
	SourceEntityID string `json:"sourceEntityId"`
	MergeTxID      Int64  `json:"mergeTxId,omitempty"`
	Deduplicated   bool   `json:"deduplicated,omitempty"`
}

type DigestTurnRequest struct {
	UserText       string `json:"userText,omitempty"`
	AssistantText  string `json:"assistantText,omitempty"`
	ToolSummary    string `json:"toolSummary,omitempty"`
	OccurredAtMs   *Int64 `json:"occurredAtMs,omitempty"`
	Source         string `json:"source,omitempty"`
	Timezone       string `json:"timezone,omitempty"`
	IdempotencyKey string `json:"-"`
}

type DigestTurnResponse struct {
	EventIDs []string `json:"eventIds,omitempty"`
	Skipped  bool     `json:"skipped"`
}

func Uint32(v uint32) *uint32 { return &v }

type ComponentView struct {
	ComponentType   string         `json:"componentType,omitempty"`
	SchemaVersion   string         `json:"schemaVersion,omitempty"`
	Payload         map[string]any `json:"payload"`
	ValidFromMs     Int64          `json:"validFromMs,omitempty"`
	ValidToMs       Int64          `json:"validToMs,omitempty"`
	Confidence      *float64       `json:"confidence,omitempty"`
	EpistemicStatus string         `json:"epistemicStatus,omitempty"`
}

type RelationView struct {
	RelationType   string `json:"relationType,omitempty"`
	Direction      string `json:"direction,omitempty"`
	TargetEntityID string `json:"targetEntityId,omitempty"`
	TargetName     string `json:"targetName,omitempty"`
	Note           string `json:"note,omitempty"`
	UpdatedAtMs    Int64  `json:"updatedAtMs,omitempty"`
}

type OpenLoopView struct {
	ID             string `json:"id,omitempty"`
	EntityID       string `json:"entityId,omitempty"`
	EntityName     string `json:"entityName,omitempty"`
	Title          string `json:"title,omitempty"`
	Detail         string `json:"detail,omitempty"`
	Status         string `json:"status,omitempty"`
	DueAtMs        Int64  `json:"dueAtMs,omitempty"`
	UpdatedAtMs    Int64  `json:"updatedAtMs,omitempty"`
	SourceMemoryID string `json:"sourceMemoryId,omitempty"`
}

type EntityView struct {
	EntityID          string                   `json:"entityId"`
	CanonicalName     string                   `json:"canonicalName"`
	EntityType        string                   `json:"entityType,omitempty"`
	Aliases           []string                 `json:"aliases,omitempty"`
	Summary           string                   `json:"summary,omitempty"`
	UpdatedAtMs       Int64                    `json:"updatedAtMs,omitempty"`
	Components        map[string]ComponentView `json:"components,omitempty"`
	TotalComponents   uint32                   `json:"totalComponents,omitempty"`
	OmittedComponents uint32                   `json:"omittedComponents,omitempty"`
	Relations         []RelationView           `json:"relations,omitempty"`
	OpenLoops         []OpenLoopView           `json:"openLoops,omitempty"`
}

type ProfileFact struct {
	Key             string `json:"key"`
	Value           any    `json:"value"`
	UpdatedAtMs     Int64  `json:"updatedAtMs,omitempty"`
	SourceMemoryID  string `json:"sourceMemoryId,omitempty"`
	EpistemicStatus string `json:"epistemicStatus,omitempty"`
}

type BriefingEntity struct {
	EntityID      string   `json:"entityId"`
	CanonicalName string   `json:"canonicalName"`
	EntityType    string   `json:"entityType,omitempty"`
	Aliases       []string `json:"aliases,omitempty"`
	Summary       string   `json:"summary,omitempty"`
	UpdatedAtMs   Int64    `json:"updatedAtMs,omitempty"`
	LastSeenAtMs  Int64    `json:"lastSeenAtMs,omitempty"`
	MentionCount  uint32   `json:"mentionCount,omitempty"`
	Salience      float32  `json:"salience,omitempty"`
	OpenLoopCount uint32   `json:"openLoopCount,omitempty"`
}

type BriefingBudget struct {
	OmittedEntities     uint32 `json:"omittedEntities,omitempty"`
	OmittedOpenLoops    uint32 `json:"omittedOpenLoops,omitempty"`
	OmittedProfileFacts uint32 `json:"omittedProfileFacts,omitempty"`
}

type BriefingRequest struct {
	MaxEntities     *uint32
	MaxOpenLoops    *uint32
	MaxProfileFacts *uint32
	EntityTypes     []string
	SinceMs         int64
	AsOfValidTimeMs int64
	IfNoneMatch     string
}

type BriefingResponse struct {
	Version       string           `json:"version,omitempty"`
	GeneratedAtMs Int64            `json:"generatedAtMs,omitempty"`
	Profile       []ProfileFact    `json:"profile,omitempty"`
	Entities      []BriefingEntity `json:"entities,omitempty"`
	OpenLoops     []OpenLoopView   `json:"openLoops,omitempty"`
	Budget        *BriefingBudget  `json:"budget,omitempty"`
	ETag          string           `json:"etag,omitempty"`
	NotModified   bool             `json:"notModified,omitempty"`
}

type GetEntityResponse struct {
	Entity *EntityView `json:"entity"`
}

type RecallRequest struct {
	Query                  string
	MaxEntities            *uint32
	MaxEvents              *uint32
	MaxComponentsPerEntity *uint32
	AsOfValidTimeMs        int64
	SeedEntityIDs          []string
	Mode                   string
}

type MemoryView struct {
	EventID           string   `json:"eventId,omitempty"`
	OccurredAtMs      Int64    `json:"occurredAtMs"`
	Summary           string   `json:"summary"`
	AffectedEntityIds []string `json:"affectedEntityIds,omitempty"`
}

type RecallBudget struct {
	OmittedEntities   uint32 `json:"omittedEntities,omitempty"`
	OmittedComponents uint32 `json:"omittedComponents,omitempty"`
	OmittedMemories   uint32 `json:"omittedMemories,omitempty"`
}

type RecallResponse struct {
	Entities []EntityView  `json:"entities"`
	Memories []MemoryView  `json:"memories"`
	Budget   *RecallBudget `json:"budget,omitempty"`
	Degraded []string      `json:"degraded,omitempty"`
}

type Client struct {
	baseURL         string
	apiKey          string
	httpClient      *http.Client
	cliVersion      string
	userAgent       string
	customUserAgent bool
}

type Option func(*Client)

func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

func WithUserAgent(ua string) Option {
	return func(c *Client) {
		if ua := strings.TrimSpace(ua); ua != "" {
			c.userAgent = ua
			c.customUserAgent = true
		}
	}
}

func WithCLIVersion(v string) Option {
	return func(c *Client) {
		if v := strings.TrimSpace(v); v != "" {
			c.cliVersion = v
			if !c.customUserAgent {
				c.userAgent = formatUserAgent(v)
			}
		}
	}
}

func formatUserAgent(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "world-cli"
	}
	return "world-cli/" + v
}

func New(baseURL, apiKey string, opts ...Option) *Client {
	ver := strings.TrimSpace(version.Version)
	c := &Client{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:  strings.TrimSpace(apiKey),
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		cliVersion: ver,
		userAgent:  formatUserAgent(ver),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *Client) WriteMemory(ctx context.Context, req WriteMemoryRequest) (WriteMemoryResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return WriteMemoryResponse{}, err
	}
	headers := map[string]string{}
	if req.IdempotencyKey != "" {
		headers["Idempotency-Key"] = req.IdempotencyKey
	}

	var out WriteMemoryResponse
	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err = c.doJSON(ctx, http.MethodPost, "/v1/memories", body, headers, &out)
		if err == nil {
			return out, nil
		}
		if attempt == maxAttempts-1 || !isRetryable(err) {
			return WriteMemoryResponse{}, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return WriteMemoryResponse{}, ctx.Err()
		case <-timer.C:
		}
	}
	return WriteMemoryResponse{}, err
}

func (c *Client) Recall(ctx context.Context, req RecallRequest) (RecallResponse, error) {
	q := url.Values{}
	q.Set("query", req.Query)
	if req.MaxEntities != nil {
		q.Set("maxEntities", strconv.FormatUint(uint64(*req.MaxEntities), 10))
	}
	if req.MaxEvents != nil {
		q.Set("maxEvents", strconv.FormatUint(uint64(*req.MaxEvents), 10))
	}
	if req.MaxComponentsPerEntity != nil {
		q.Set("maxComponentsPerEntity", strconv.FormatUint(uint64(*req.MaxComponentsPerEntity), 10))
	}
	if req.AsOfValidTimeMs != 0 {
		q.Set("asOfValidTimeMs", strconv.FormatInt(req.AsOfValidTimeMs, 10))
	}
	for _, seed := range req.SeedEntityIDs {
		if s := strings.TrimSpace(seed); s != "" {
			q.Add("seedEntityIds", s)
		}
	}
	if mode := strings.TrimSpace(req.Mode); mode != "" {
		q.Set("mode", mode)
	}
	var out RecallResponse
	err := c.doJSON(ctx, http.MethodGet, "/v1/memories:recall?"+q.Encode(), nil, nil, &out)
	if out.Entities == nil {
		out.Entities = []EntityView{}
	}
	if out.Memories == nil {
		out.Memories = []MemoryView{}
	}
	return out, err
}

func (c *Client) GetBriefing(ctx context.Context, req BriefingRequest) (BriefingResponse, error) {
	q := url.Values{}
	if req.MaxEntities != nil {
		q.Set("maxEntities", strconv.FormatUint(uint64(*req.MaxEntities), 10))
	}
	if req.MaxOpenLoops != nil {
		q.Set("maxOpenLoops", strconv.FormatUint(uint64(*req.MaxOpenLoops), 10))
	}
	if req.MaxProfileFacts != nil {
		q.Set("maxProfileFacts", strconv.FormatUint(uint64(*req.MaxProfileFacts), 10))
	}
	for _, t := range req.EntityTypes {
		if trimmed := strings.TrimSpace(t); trimmed != "" {
			q.Add("entityTypes", trimmed)
		}
	}
	if req.SinceMs != 0 {
		q.Set("sinceMs", strconv.FormatInt(req.SinceMs, 10))
	}
	if req.AsOfValidTimeMs != 0 {
		q.Set("asOfValidTimeMs", strconv.FormatInt(req.AsOfValidTimeMs, 10))
	}
	path := "/v1/briefing"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return BriefingResponse{}, err
	}
	c.applyDefaultHeaders(httpReq)
	httpReq.Header.Set("Accept", "application/json")
	if c.apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	if inm := strings.TrimSpace(req.IfNoneMatch); inm != "" {
		httpReq.Header.Set("If-None-Match", inm)
	}
	res, err := c.httpClient.Do(httpReq)
	if err != nil {
		return BriefingResponse{}, err
	}
	defer res.Body.Close()
	etag := strings.TrimSpace(res.Header.Get("ETag"))
	if res.StatusCode == http.StatusNotModified {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return BriefingResponse{ETag: etag, NotModified: true}, nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return BriefingResponse{}, err
	}
	if res.StatusCode >= 400 {
		return BriefingResponse{}, parseAPIError(res.StatusCode, raw)
	}
	var out BriefingResponse
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return BriefingResponse{}, err
		}
	}
	out.ETag = etag
	return out, nil
}

func (c *Client) GetEntity(ctx context.Context, entityID string, asOfValidTimeMs int64) (GetEntityResponse, error) {
	path := "/v1/entities/" + url.PathEscape(entityID)
	if asOfValidTimeMs != 0 {
		q := url.Values{}
		q.Set("asOfValidTimeMs", strconv.FormatInt(asOfValidTimeMs, 10))
		path += "?" + q.Encode()
	}
	var out GetEntityResponse
	err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out)
	return out, err
}

func (c *Client) RetractMemory(ctx context.Context, req RetractMemoryRequest) (RetractMemoryResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return RetractMemoryResponse{}, err
	}
	headers := map[string]string{}
	if req.IdempotencyKey != "" {
		headers["Idempotency-Key"] = req.IdempotencyKey
	}
	path := "/v1/memories/" + url.PathEscape(req.EventID) + ":retract"

	var out RetractMemoryResponse
	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err = c.doJSON(ctx, http.MethodPost, path, body, headers, &out)
		if err == nil {
			return out, nil
		}
		if attempt == maxAttempts-1 || !isRetryable(err) {
			return RetractMemoryResponse{}, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return RetractMemoryResponse{}, ctx.Err()
		case <-timer.C:
		}
	}
	return RetractMemoryResponse{}, err
}

func (c *Client) SupersedeMemory(ctx context.Context, req SupersedeMemoryRequest) (SupersedeMemoryResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return SupersedeMemoryResponse{}, err
	}
	headers := map[string]string{}
	if req.IdempotencyKey != "" {
		headers["Idempotency-Key"] = req.IdempotencyKey
	}
	path := "/v1/memories/" + url.PathEscape(req.EventID) + ":supersede"

	var out SupersedeMemoryResponse
	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err = c.doJSON(ctx, http.MethodPost, path, body, headers, &out)
		if err == nil {
			return out, nil
		}
		if attempt == maxAttempts-1 || !isRetryable(err) {
			return SupersedeMemoryResponse{}, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return SupersedeMemoryResponse{}, ctx.Err()
		case <-timer.C:
		}
	}
	return SupersedeMemoryResponse{}, err
}

func (c *Client) MergeEntities(ctx context.Context, req MergeEntitiesRequest) (MergeEntitiesResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return MergeEntitiesResponse{}, err
	}
	headers := map[string]string{}
	if req.IdempotencyKey != "" {
		headers["Idempotency-Key"] = req.IdempotencyKey
	}
	path := "/v1/entities/" + url.PathEscape(req.TargetEntityID) + ":merge"

	var out MergeEntitiesResponse
	const maxAttempts = 3
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err = c.doJSON(ctx, http.MethodPost, path, body, headers, &out)
		if err == nil {
			return out, nil
		}
		if attempt == maxAttempts-1 || !isRetryable(err) {
			return MergeEntitiesResponse{}, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 200 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return MergeEntitiesResponse{}, ctx.Err()
		case <-timer.C:
		}
	}
	return MergeEntitiesResponse{}, err
}

func (c *Client) DigestTurn(ctx context.Context, req DigestTurnRequest) (DigestTurnResponse, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return DigestTurnResponse{}, err
	}
	headers := map[string]string{}
	if req.IdempotencyKey != "" {
		headers["Idempotency-Key"] = req.IdempotencyKey
	}

	var out DigestTurnResponse
	const maxAttempts = 2
	for attempt := 0; attempt < maxAttempts; attempt++ {
		err = c.doJSON(ctx, http.MethodPost, "/v1/memories:digest", body, headers, &out)
		if err == nil {
			return out, nil
		}
		if attempt == maxAttempts-1 || !isRetryable(err) {
			return DigestTurnResponse{}, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return DigestTurnResponse{}, ctx.Err()
		case <-timer.C:
		}
	}
	return DigestTurnResponse{}, err
}

func (c *Client) Health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/healthz", nil)
	if err != nil {
		return err
	}
	c.applyDefaultHeaders(req)
	res, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode >= 400 {
		return &APIError{HTTPStatus: res.StatusCode, Message: "health check failed"}
	}
	return nil
}

// VerifyAuth checks whether the configured API key is accepted by the server.
func (c *Client) VerifyAuth(ctx context.Context) error {
	var out GetEntityResponse
	err := c.doJSON(ctx, http.MethodGet, "/v1/entities/__world_cli_auth_probe__", nil, nil, &out)
	if err == nil {
		return nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && (apiErr.HTTPStatus == http.StatusNotFound || apiErr.Code == "not_found") {
		return nil
	}
	return err
}

func (c *Client) applyDefaultHeaders(req *http.Request) {
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	if c.cliVersion != "" {
		req.Header.Set(HeaderCLIVersion, c.cliVersion)
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, body []byte, extraHeaders map[string]string, target any) error {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return err
	}
	c.applyDefaultHeaders(req)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}

	res, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 400 {
		return parseAPIError(res.StatusCode, raw)
	}
	if target == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	return json.Unmarshal(raw, target)
}

func parseAPIError(status int, raw []byte) error {
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &env); err == nil {
		if env.Error.Code != "" || env.Error.Message != "" {
			return &APIError{HTTPStatus: status, Code: env.Error.Code, Message: env.Error.Message}
		}
		if env.Message != "" {
			return &APIError{HTTPStatus: status, Message: env.Message}
		}
	}
	msg := strings.TrimSpace(string(raw))
	if len(msg) > 256 {
		msg = msg[:256] + "..."
	}
	return &APIError{HTTPStatus: status, Message: msg}
}

func isRetryable(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.HTTPStatus == http.StatusServiceUnavailable || apiErr.HTTPStatus == http.StatusTooManyRequests || apiErr.Code == "unavailable"
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

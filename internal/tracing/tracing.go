// Package tracing provides OpenTelemetry-based distributed tracing for the
// coding-platform. It instruments agent loops, LLM calls, tool executions,
// orchestrator workflow phases, and planner/subagent operations.
//
// Usage:
//
//	shutdown, err := tracing.Init(ctx, tracing.Config{...})
//	defer shutdown(ctx)
//
// Once initialised, use the helper functions (StartAgentSpan, StartLLMSpan, etc.)
// to create spans with semantic attributes.
package tracing

import (
	"context"
	"fmt"
	"log"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.24.0"
	"go.opentelemetry.io/otel/trace"
)

// ──────────────────────────────────────────────────────────────────────────────
// Configuration
// ──────────────────────────────────────────────────────────────────────────────

// Config holds tracing configuration.
type Config struct {
	Enabled      bool    `json:"enabled"`       // master switch
	Exporter     string  `json:"exporter"`      // "otlp", "stdout", "none"
	OTLPEndpoint string  `json:"otlp_endpoint"` // e.g. "localhost:4318"
	OTLPInsecure bool    `json:"otlp_insecure"` // skip TLS for local dev
	ServiceName  string  `json:"service_name"`  // e.g. "coding-platform"
	SampleRate   float64 `json:"sample_rate"`   // 0.0–1.0 (1.0 = trace everything)
}

// DefaultConfig returns sensible defaults (tracing enabled, stdout exporter).
func DefaultConfig() Config {
	return Config{
		Enabled:      false,
		Exporter:     "stdout",
		OTLPEndpoint: "localhost:4318",
		OTLPInsecure: true,
		ServiceName:  "coding-platform",
		SampleRate:   1.0,
	}
}

// ──────────────────────────────────────────────────────────────────────────────
// Initialisation
// ──────────────────────────────────────────────────────────────────────────────

const tracerName = "github.com/nambui/coding-platform"

// tracer is the package-level tracer instance.
var tracer trace.Tracer

func init() {
	// Default to a no-op tracer until Init() is called.
	tracer = otel.Tracer(tracerName)
}

// Tracer returns the package-level tracer. Safe to call before Init()
// (returns a no-op tracer).
func Tracer() trace.Tracer {
	return tracer
}

// Init configures the global OpenTelemetry TracerProvider and returns a
// shutdown function. Call shutdown in a defer from main().
// If cfg.Enabled is false, this is a no-op.
func Init(ctx context.Context, cfg Config) (shutdown func(context.Context) error, err error) {
	noop := func(context.Context) error { return nil }

	if !cfg.Enabled {
		log.Println("[tracing] Tracing disabled")
		return noop, nil
	}

	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceNameKey.String(cfg.ServiceName),
			attribute.String("service.version", "dev"),
		),
	)
	if err != nil {
		return noop, fmt.Errorf("tracing resource: %w", err)
	}

	var exporter sdktrace.SpanExporter
	switch cfg.Exporter {
	case "otlp":
		opts := []otlptracehttp.Option{
			otlptracehttp.WithEndpoint(cfg.OTLPEndpoint),
		}
		if cfg.OTLPInsecure {
			opts = append(opts, otlptracehttp.WithInsecure())
		}
		exporter, err = otlptracehttp.New(ctx, opts...)
		if err != nil {
			return noop, fmt.Errorf("otlp exporter: %w", err)
		}
		log.Printf("[tracing] OTLP exporter → %s (insecure=%t)", cfg.OTLPEndpoint, cfg.OTLPInsecure)

	case "stdout":
		exporter, err = stdouttrace.New(stdouttrace.WithPrettyPrint())
		if err != nil {
			return noop, fmt.Errorf("stdout exporter: %w", err)
		}
		log.Println("[tracing] stdout exporter enabled")

	default:
		log.Printf("[tracing] Unknown exporter %q — using no-op", cfg.Exporter)
		return noop, nil
	}

	sampler := sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.SampleRate))
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
		sdktrace.WithSampler(sampler),
	)

	otel.SetTracerProvider(tp)
	tracer = tp.Tracer(tracerName)

	log.Printf("[tracing] Initialised (exporter=%s, sample_rate=%.2f)", cfg.Exporter, cfg.SampleRate)

	return func(ctx context.Context) error {
		log.Println("[tracing] Shutting down…")
		return tp.Shutdown(ctx)
	}, nil
}

// ──────────────────────────────────────────────────────────────────────────────
// Semantic attribute keys
// ──────────────────────────────────────────────────────────────────────────────

var (
	AttrSessionID      = attribute.Key("session.id")
	AttrAgentName      = attribute.Key("agent.name")
	AttrAgentIteration = attribute.Key("agent.iteration")
	AttrAgentMaxIter   = attribute.Key("agent.max_iterations")
	AttrToolName       = attribute.Key("tool.name")
	AttrToolIsError    = attribute.Key("tool.is_error")
	AttrToolDuration   = attribute.Key("tool.duration_ms")
	AttrLLMProvider    = attribute.Key("llm.provider")
	AttrLLMModel       = attribute.Key("llm.model")
	AttrLLMPromptTok   = attribute.Key("llm.prompt_tokens")
	AttrLLMCompTok     = attribute.Key("llm.completion_tokens")
	AttrLLMTotalTok    = attribute.Key("llm.total_tokens")
	AttrLLMToolCalls   = attribute.Key("llm.tool_call_count")
	AttrPhase          = attribute.Key("orchestrator.phase")
	AttrLoopCount      = attribute.Key("orchestrator.loop_count")
	AttrPlanStrategy   = attribute.Key("planner.strategy")
	AttrPlanSubtasks   = attribute.Key("planner.subtask_count")
	AttrSubAgentID     = attribute.Key("subagent.id")
	AttrSubAgentTask   = attribute.Key("subagent.task")
	AttrParentAgent    = attribute.Key("subagent.parent")
)

// ──────────────────────────────────────────────────────────────────────────────
// Span helpers — Agent Loop
// ──────────────────────────────────────────────────────────────────────────────

// StartAgentSpan starts a span for an entire agent execution (all iterations).
func StartAgentSpan(ctx context.Context, agentName, sessionID string) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, "agent.execute",
		trace.WithAttributes(
			AttrAgentName.String(agentName),
			AttrSessionID.String(sessionID),
		),
		trace.WithSpanKind(trace.SpanKindInternal),
	)
	return ctx, span
}

// StartIterationSpan starts a child span for a single ReAct iteration.
func StartIterationSpan(ctx context.Context, agentName string, iteration, maxIter int) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, fmt.Sprintf("agent.iteration.%d", iteration),
		trace.WithAttributes(
			AttrAgentName.String(agentName),
			AttrAgentIteration.Int(iteration),
			AttrAgentMaxIter.Int(maxIter),
		),
	)
	return ctx, span
}

// ──────────────────────────────────────────────────────────────────────────────
// Span helpers — LLM calls
// ──────────────────────────────────────────────────────────────────────────────

// StartLLMSpan starts a span for an LLM chat request.
func StartLLMSpan(ctx context.Context, providerName, model string) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, "llm.chat",
		trace.WithAttributes(
			AttrLLMProvider.String(providerName),
			AttrLLMModel.String(model),
		),
		trace.WithSpanKind(trace.SpanKindClient),
	)
	return ctx, span
}

// EndLLMSpan records token usage and finishes the span.
func EndLLMSpan(span trace.Span, promptTokens, completionTokens, totalTokens, toolCallCount int, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		span.SetStatus(codes.Ok, "")
	}
	span.SetAttributes(
		AttrLLMPromptTok.Int(promptTokens),
		AttrLLMCompTok.Int(completionTokens),
		AttrLLMTotalTok.Int(totalTokens),
		AttrLLMToolCalls.Int(toolCallCount),
	)
	span.End()
}

// ──────────────────────────────────────────────────────────────────────────────
// Span helpers — Tool execution
// ──────────────────────────────────────────────────────────────────────────────

// StartToolSpan starts a span for a tool invocation.
func StartToolSpan(ctx context.Context, agentName, toolName string) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, "tool.execute."+toolName,
		trace.WithAttributes(
			AttrAgentName.String(agentName),
			AttrToolName.String(toolName),
		),
	)
	return ctx, span
}

// EndToolSpan records the result and finishes the span.
func EndToolSpan(span trace.Span, isError bool, duration time.Duration) {
	span.SetAttributes(
		AttrToolIsError.Bool(isError),
		AttrToolDuration.Int64(duration.Milliseconds()),
	)
	if isError {
		span.SetStatus(codes.Error, "tool execution failed")
	} else {
		span.SetStatus(codes.Ok, "")
	}
	span.End()
}

// ──────────────────────────────────────────────────────────────────────────────
// Span helpers — Orchestrator
// ──────────────────────────────────────────────────────────────────────────────

// StartWorkflowSpan starts a root span for the entire orchestrator workflow.
func StartWorkflowSpan(ctx context.Context, sessionID string) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, "orchestrator.workflow",
		trace.WithAttributes(AttrSessionID.String(sessionID)),
		trace.WithSpanKind(trace.SpanKindInternal),
	)
	return ctx, span
}

// StartPhaseSpan starts a span for a workflow phase (analyze, confirm, execute, etc.).
func StartPhaseSpan(ctx context.Context, sessionID, phase string) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, "orchestrator.phase."+phase,
		trace.WithAttributes(
			AttrSessionID.String(sessionID),
			AttrPhase.String(phase),
		),
	)
	return ctx, span
}

// StartLoopSpan starts a span for a single workflow loop iteration.
func StartLoopSpan(ctx context.Context, sessionID string, loopCount int) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, fmt.Sprintf("orchestrator.loop.%d", loopCount),
		trace.WithAttributes(
			AttrSessionID.String(sessionID),
			AttrLoopCount.Int(loopCount),
		),
	)
	return ctx, span
}

// ──────────────────────────────────────────────────────────────────────────────
// Span helpers — Planner / SubAgents
// ──────────────────────────────────────────────────────────────────────────────

// StartPlanSpan starts a span for plan creation.
func StartPlanSpan(ctx context.Context, parentAgent string) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, "planner.create_plan",
		trace.WithAttributes(AttrAgentName.String(parentAgent)),
	)
	return ctx, span
}

// EndPlanSpan records plan metadata and finishes the span.
func EndPlanSpan(span trace.Span, strategy string, subtaskCount int, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	} else {
		span.SetStatus(codes.Ok, "")
		span.SetAttributes(
			AttrPlanStrategy.String(strategy),
			AttrPlanSubtasks.Int(subtaskCount),
		)
	}
	span.End()
}

// StartPlanExecutionSpan starts a span for the execution of an entire plan.
func StartPlanExecutionSpan(ctx context.Context, parentAgent, strategy string, subtaskCount int) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, "planner.execute_plan",
		trace.WithAttributes(
			AttrAgentName.String(parentAgent),
			AttrPlanStrategy.String(strategy),
			AttrPlanSubtasks.Int(subtaskCount),
		),
	)
	return ctx, span
}

// StartSubAgentSpan starts a span for a single subagent execution.
func StartSubAgentSpan(ctx context.Context, subAgentName, parentAgent, taskTitle string) (context.Context, trace.Span) {
	ctx, span := tracer.Start(ctx, "subagent.execute",
		trace.WithAttributes(
			AttrSubAgentID.String(subAgentName),
			AttrParentAgent.String(parentAgent),
			AttrSubAgentTask.String(taskTitle),
		),
	)
	return ctx, span
}

// ──────────────────────────────────────────────────────────────────────────────
// Utility
// ──────────────────────────────────────────────────────────────────────────────

// SpanFromContext returns the current span from context.
func SpanFromContext(ctx context.Context) trace.Span {
	return trace.SpanFromContext(ctx)
}

// RecordError records an error on the span from context.
func RecordError(ctx context.Context, err error) {
	if err != nil {
		span := trace.SpanFromContext(ctx)
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
}

// AddEvent adds a timestamped event to the current span.
func AddEvent(ctx context.Context, name string, attrs ...attribute.KeyValue) {
	trace.SpanFromContext(ctx).AddEvent(name, trace.WithAttributes(attrs...))
}

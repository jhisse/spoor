# /// script
# requires-python = ">=3.12"
# dependencies = ["anthropic==2.17.0", "opentelemetry-sdk==1.46.1", "opentelemetry-exporter-otlp-proto-http==1.46.1"]
# [tool.uv]
# exclude-newer = "2026-12-06T14:01:00Z"
# ///
# The SDK traces its own calls (since 1.14.0) once a global tracer provider
# is set. Content mode puts the messages on the span; the default,
# metadata_only, sends the same usage without them.
import sys

from anthropic import Anthropic
from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor

SCENARIO = sys.argv[1] if len(sys.argv) > 1 else "plain"
QUESTION = "Weather in Paris?" if SCENARIO == "tool" else "Capital of France?"
MODEL = "claude-haiku-4-5"
provider = TracerProvider()
provider.add_span_processor(SimpleSpanProcessor(OTLPSpanExporter()))
trace.set_tracer_provider(provider)
client = Anthropic(open_telemetry={"traces": {"content_mode": "content"}, "conversation_id": "capture-session"})
messages = [{"role": "user", "content": QUESTION}]
args = {"model": MODEL, "max_tokens": 1 if SCENARIO == "truncated" else 64, "system": "Answer in one word."}
if SCENARIO != "tool":
    client.messages.create(messages=messages, **args)
else:
    args["tools"] = [{"name": "get_weather", "description": "Weather in a city", "input_schema": {"type": "object", "properties": {"city": {"type": "string"}}, "required": ["city"]}}]
    with trace.get_tracer("capture").start_as_current_span("weather-agent"):
        call = client.messages.create(messages=messages, **args)
        result = {"type": "tool_result", "tool_use_id": call.content[0].id, "content": "18 C, clear"}
        messages += [{"role": "assistant", "content": [call.content[0].model_dump()]}, {"role": "user", "content": [result]}]
        client.messages.create(messages=messages, **args)

# /// script
# requires-python = ">=3.12"
# dependencies = [
#   "opentelemetry-instrumentation-genai-openai @ git+https://github.com/open-telemetry/opentelemetry-python-genai@771329d0048c61b916b8a7fc009dfd3b0771845d#subdirectory=instrumentation/opentelemetry-instrumentation-genai-openai",
#   "opentelemetry-util-genai[wrapt] @ git+https://github.com/open-telemetry/opentelemetry-python-genai@771329d0048c61b916b8a7fc009dfd3b0771845d#subdirectory=util/opentelemetry-util-genai",
#   "openai==3.65.0", "httpx==0.29.0", "opentelemetry-sdk==1.46.1", "opentelemetry-exporter-otlp-proto-http==1.46.1"]
# [tool.uv]
# exclude-newer = "2026-12-07T00:00:00Z"
# ///
# Pinned to a commit of opentelemetry-python-genai, not to a release: 1.3b0, the
# newest, still writes the message attributes as JSON text. This commit sends
# them as OTLP arrays and maps, which semantic-conventions-genai 0.1.0 requires.
import os
import sys

from openai import OpenAI
from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.instrumentation.genai.openai import OpenAIInstrumentor
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor

os.environ["OTEL_INSTRUMENTATION_GENAI_CAPTURE_MESSAGE_CONTENT"] = "span_only"
SCENARIO = sys.argv[1] if len(sys.argv) > 1 else "plain"
QUESTION = "Weather in Paris?" if SCENARIO == "tool" else "Capital of France?"

provider = TracerProvider()
provider.add_span_processor(SimpleSpanProcessor(OTLPSpanExporter()))
trace.set_tracer_provider(provider)
OpenAIInstrumentor().instrument(tracer_provider=provider)
client = OpenAI()
messages = [{"role": "system", "content": "Answer in one word."}, {"role": "user", "content": QUESTION}]
tools = [{"type": "function", "function": {"name": "get_weather", "description": "Weather in a city", "parameters": {"type": "object", "properties": {"city": {"type": "string"}}, "required": ["city"]}}}]
if SCENARIO != "tool":
    client.chat.completions.create(model="gpt-4o-mini", messages=messages)
else:
    with trace.get_tracer("capture").start_as_current_span("weather-agent"):
        call = client.chat.completions.create(model="gpt-4o-mini", messages=messages, tools=tools).choices[0].message
        messages += [call.model_dump(exclude_none=True), {"role": "tool", "tool_call_id": call.tool_calls[0].id, "content": "18 C, clear"}]
        client.chat.completions.create(model="gpt-4o-mini", messages=messages, tools=tools)

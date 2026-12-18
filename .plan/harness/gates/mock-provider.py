#!/usr/bin/env python3
"""Loopback stand-in for the model APIs that coding harnesses call.

Serves Anthropic Messages, OpenAI Chat Completions and OpenAI Responses, so the
real Claude Code, Codex, Copilot and Pi CLIs can run with no account and no
network. Every answer names the model and how many task prompts the request held,
which lets a check prove that a resumed session kept its history.

Usage: mock-provider.py PORT LOG_FILE
While LOG_FILE.limit exists, every model request is refused with the HTTP status
written in it, or 429.
"""
import json
import os
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT, LOG = int(sys.argv[1]), sys.argv[2]
LIMIT_MESSAGE = "Mock usage limit reached"


def user_text(message):
    content = message.get("content", "")
    if isinstance(content, str):
        return content
    return " ".join(part.get("text", "") for part in content if isinstance(part, dict))


def user_turns(body):
    messages = body.get("messages") or body.get("input") or []
    if isinstance(messages, str):
        return [messages]
    return [user_text(m) for m in messages if isinstance(m, dict) and m.get("role") == "user"]


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def reply(self, status, payload, kind="application/json"):
        data = payload if isinstance(payload, bytes) else json.dumps(payload).encode()
        self.send_response(status)
        self.send_header("Content-Type", kind)
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def events(self, items):
        lines = []
        for item in items:
            if "type" in item:
                lines.append("event: " + item["type"])
            lines.append("data: " + json.dumps(item) + "\n")
        self.reply(200, ("\n".join(lines) + "\n").encode(), "text/event-stream")

    def do_HEAD(self):
        self.reply(200, b"")

    def do_GET(self):
        self.reply(200, {"object": "list", "data": [{"id": "mock-model", "object": "model"}], "models": []})

    def do_POST(self):
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        try:
            body = json.loads(raw or b"{}")
        except ValueError:
            body = {}
        path = self.path.split("?")[0]
        if path.endswith("/count_tokens"):
            return self.reply(200, {"input_tokens": 10})
        if not path.endswith(("/messages", "/chat/completions", "/responses")):
            return self.reply(200, {})
        turns = user_turns(body)
        limited = os.path.exists(LOG + ".limit")
        with open(LOG, "a") as log:
            log.write(json.dumps({"path": path, "model": body.get("model"), "limited": limited, "turns": turns}) + "\n")
        if limited:
            error = {"type": "rate_limit_error", "code": "rate_limit_exceeded", "message": LIMIT_MESSAGE}
            with open(LOG + ".limit") as limit:
                status = int(limit.read().strip() or 429)
            return self.reply(status, {"type": "error", "error": error})
        # Claude Code joins a refused prompt and the next one into a single message.
        seen = "\n".join(turns)
        prompts = sum(seen.count(mark) for mark in ("[MOCK-TASK]", "Continue where you left off"))
        text = "## Summary\n\nMock answer from %s with %d task turns." % (body.get("model"), prompts)
        if path.endswith("/messages"):
            return self.anthropic_messages(body, text)
        if path.endswith("/responses"):
            return self.openai_responses(body, text)
        return self.openai_chat(body, text)

    def anthropic_messages(self, body, text):
        message = {"id": "msg_mock", "type": "message", "role": "assistant", "model": body.get("model"),
                   "content": [], "stop_reason": None, "stop_sequence": None,
                   "usage": {"input_tokens": 10, "output_tokens": 1}}
        if not body.get("stream"):
            return self.reply(200, {**message, "content": [{"type": "text", "text": text}], "stop_reason": "end_turn"})
        self.events([
            {"type": "message_start", "message": message},
            {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}},
            {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": text}},
            {"type": "content_block_stop", "index": 0},
            {"type": "message_delta", "delta": {"stop_reason": "end_turn", "stop_sequence": None},
             "usage": {"output_tokens": 9}},
            {"type": "message_stop"},
        ])

    def openai_responses(self, body, text):
        part = {"type": "output_text", "text": text, "annotations": []}
        item = {"type": "message", "id": "item_mock", "role": "assistant", "status": "completed", "content": [part]}
        usage = {"input_tokens": 10, "input_tokens_details": {"cached_tokens": 0}, "output_tokens": 9,
                 "output_tokens_details": {"reasoning_tokens": 0}, "total_tokens": 19}
        done = {"id": "resp_mock", "object": "response", "model": body.get("model"), "status": "completed",
                "output": [item], "usage": usage}
        if not body.get("stream"):
            return self.reply(200, done)
        where = {"item_id": "item_mock", "output_index": 0, "content_index": 0}
        self.events([
            {"type": "response.created", "response": {**done, "status": "in_progress", "output": []}},
            {"type": "response.output_item.added", "output_index": 0,
             "item": {**item, "status": "in_progress", "content": []}},
            {"type": "response.content_part.added", **where, "part": {**part, "text": ""}},
            {"type": "response.output_text.delta", **where, "delta": text},
            {"type": "response.output_text.done", **where, "text": text},
            {"type": "response.content_part.done", **where, "part": part},
            {"type": "response.output_item.done", "output_index": 0, "item": item},
            {"type": "response.completed", "response": done},
        ])

    def openai_chat(self, body, text):
        base = {"id": "chat_mock", "created": 1, "model": body.get("model")}
        usage = {"prompt_tokens": 10, "completion_tokens": 9, "total_tokens": 19}
        if not body.get("stream"):
            choice = {"index": 0, "message": {"role": "assistant", "content": text}, "finish_reason": "stop"}
            return self.reply(200, {**base, "object": "chat.completion", "choices": [choice], "usage": usage})
        chunk = {**base, "object": "chat.completion.chunk"}
        steps = [
            {**chunk, "choices": [{"index": 0, "delta": {"role": "assistant", "content": text}, "finish_reason": None}]},
            {**chunk, "choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]},
            {**chunk, "choices": [], "usage": usage},
        ]
        data = "".join("data: " + json.dumps(step) + "\n\n" for step in steps) + "data: [DONE]\n\n"
        self.reply(200, data.encode(), "text/event-stream")


ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()

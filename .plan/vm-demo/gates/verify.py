import json
import urllib.request

client = urllib.request.build_opener(urllib.request.ProxyHandler({}))
base = "http://127.0.0.1:18881"
def get(path):
    with client.open(base + path, timeout=10) as result:
        return json.load(result)

status = get("/api/status")
assert status["healthy"], status
schedule = status["schedule"]
assert schedule["start"] == "22:00" and schedule["stop_after"] == "07:30", schedule
assert schedule["timezone"] == "Asia/Jerusalem", schedule
assert schedule["days"] == ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday"], schedule
assert "T22:00:00" in status["next"], status["next"]
settings = get("/api/settings")["values"]
assert settings["claude"]["command"][0] == "/opt/nightagent/bin/fake-claude"
assert settings["report"]["url"] == "http://127.0.0.1:18991"
assert settings["folders"]["snapshot"] == "keep"
names = {item["name"] for item in get("/api/prompts")}
expected = {"1a-budget-demo.md", "2a-follow-up.md", "1b-independent-review.md"}
assert expected <= names, names
result = next(run for run in status["runs"] if expected <= {step["name"] for step in run["steps"]})
steps = {step["name"]: step for step in result["steps"]}
assert all(steps[name]["status"] == "done" and steps[name]["report"] == "ready" for name in expected), steps
assert steps["1a-budget-demo.md"]["attempts"] == 2 and steps["1a-budget-demo.md"]["waits"] == 1
with client.open(base + "/responses/" + result["id"] + "/1a-budget-demo.html", timeout=10) as report:
    assert b"Execution timeline" in report.read()
print("Schedule, starter prompts, budget resume, and report verified")

"""读取 device-agent 写在运行目录里的小智状态，并写出音乐页的开关。不依赖 Flask。"""
import json
import os


def read_xiaozhi_status(path):
    """文件不存在、还没启用或内容损坏时返回空字典。"""
    try:
        with open(path, encoding="utf-8") as f:
            data = json.load(f)
    except (OSError, ValueError):
        return {}
    if not isinstance(data, dict):
        return {}
    phase = data.get("phase") if isinstance(data.get("phase"), str) else ""
    code = data.get("code") if isinstance(data.get("code"), str) else ""
    message = data.get("message") if isinstance(data.get("message"), str) else ""
    lines = dialogue_lines(data.get("lines"))
    if not phase and not code and not lines:
        return {}
    status = {"phase": phase, "code": code, "message": message, "connected": data.get("connected") is True}
    if lines:
        status["lines"] = lines
    return status


DEVICE_STALE_SECONDS = 30
ROOM_STATES = ("none", "joining", "joined")
MCP_STATES = ("off", "connecting", "connected")


def read_device_status(path, now):
    """读 device-agent 写的连接状态。文件缺失或损坏返回空字典；
    超过 30 秒没刷新说明 device-agent 停了，返回 stale。now 是秒。"""
    try:
        with open(path, encoding="utf-8") as f:
            data = json.load(f)
    except (OSError, ValueError):
        return {}
    if not isinstance(data, dict):
        return {}
    updated = line_time(data.get("updated"))
    if updated is None:
        return {}
    room = data.get("room") if data.get("room") in ROOM_STATES else "none"
    mcp = data.get("mcp") if data.get("mcp") in MCP_STATES else "off"
    return {
        "signal": data.get("signal") is True,
        "room": room,
        "mcp": mcp,
        "stale": now - updated / 1000.0 > DEVICE_STALE_SECONDS,
    }


def dialogue_lines(raw):
    """只保留你和小智的成句文本。"""
    if not isinstance(raw, list):
        return []
    lines = []
    for item in raw:
        if not isinstance(item, dict):
            continue
        role = item.get("role")
        text = item.get("text")
        if role not in ("user", "assistant") or not isinstance(text, str):
            continue
        text = text.strip()
        if not text or is_tool_line(text):
            continue
        line = {"role": role, "text": text}
        stamp = line_time(item.get("time"))
        if stamp is not None:
            line["time"] = stamp
        lines.append(line)
    return lines


def is_tool_line(text):
    """云端会把工具调用塞进一句文本，例如 % get_weather...，这句话并没有被说出来。"""
    text = text.strip()
    if text.startswith("%"):
        return True
    if "(" not in text or not text.endswith(")") or "{" not in text:
        return False
    name = text.split("(", 1)[0].strip()
    if not name:
        return False
    for ch in name:
        if not (ch.isalnum() or ch == "_"):
            return False
    return True


def line_time(value):
    """只接受正的毫秒时间。布尔值在 Python 里也是整数，要先排除。"""
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        return None
    if isinstance(value, float):
        if value != int(value):
            return None
        value = int(value)
    if value <= 0:
        return None
    return value


def next_xiaozhi_control(voice, restart, body):
    """根据页面请求算出下一份开关。voice 缺省则保持原值；restart 为 true 时序号加一。"""
    if not isinstance(body, dict):
        body = {}
    if "voice" in body:
        if not isinstance(body.get("voice"), bool):
            raise ValueError("voice 需要是布尔值")
        voice = body["voice"]
    if not isinstance(voice, bool):
        voice = True
    if isinstance(restart, bool) or not isinstance(restart, int) or restart < 0:
        restart = 0
    if body.get("restart") is True:
        restart += 1
    return voice, restart


def write_xiaozhi_control(path, voice, restart):
    """先写临时文件再改名，device-agent 不会读到半份内容。"""
    body = json.dumps({"voice": bool(voice), "restart": int(restart)}) + "\n"
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        f.write(body)
        f.flush()
        os.fsync(f.fileno())
    os.replace(tmp, path)

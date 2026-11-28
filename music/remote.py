"""下载小智点的网络 MP3。不依赖 Flask，需兼容 Python 3.6。"""
import os
import urllib.parse
import urllib.request

MAX_REMOTE_BYTES = 50 * 1024 * 1024
CHUNK = 64 * 1024


class RemoteError(Exception):
    pass


def clean_url(raw):
    """只接受带主机名的 http / https 地址。"""
    if not isinstance(raw, str):
        raise RemoteError("url 需要是字符串")
    url = raw.strip()
    parts = urllib.parse.urlsplit(url)
    if parts.scheme not in ("http", "https") or not parts.netloc:
        raise RemoteError("只支持 http 或 https 地址")
    return url


def clean_title(raw):
    title = raw.strip() if isinstance(raw, str) else ""
    return title[:80] or "小智点播"


def download(url, dest, max_bytes=MAX_REMOTE_BYTES, timeout=30, cancelled=None):
    """先写临时文件再改名，播放器不会读到半首歌。cancelled() 为真时放弃。"""
    req = urllib.request.Request(url, headers={"User-Agent": "nexcall-orangepi/1.0"})
    tmp = dest + ".part"
    total = 0
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp, open(tmp, "wb") as out:
            # 网易云等对不能播的歌会返回 200 的网页
            if (resp.headers.get("Content-Type") or "").lower().startswith("text/"):
                raise RemoteError("地址返回的是网页，不是音频")
            length = resp.headers.get("Content-Length")
            if length and length.isdigit() and int(length) > max_bytes:
                raise RemoteError("文件超过 %d MB" % (max_bytes // (1024 * 1024)))
            while True:
                if cancelled is not None and cancelled():
                    raise RemoteError("已取消")
                chunk = resp.read(CHUNK)
                if not chunk:
                    break
                total += len(chunk)
                if total > max_bytes:
                    raise RemoteError("文件超过 %d MB" % (max_bytes // (1024 * 1024)))
                out.write(chunk)
        if total == 0:
            raise RemoteError("下载到的文件是空的")
        os.replace(tmp, dest)
    except RemoteError:
        _discard(tmp)
        raise
    except (OSError, ValueError) as exc:
        _discard(tmp)
        raise RemoteError("下载失败：%s" % exc)
    return total


def speech_actions(was_speaking, speaking, call_active, has_ready):
    """每秒根据小智说话状态决定做什么。

    pause：小智开口，先停音乐；resume：小智说完，接着放它点的歌；
    play：下载好的歌在小智说完、没有通话时开始放。
    """
    actions = []
    if speaking and not was_speaking:
        actions.append("pause")
    if not speaking and was_speaking and not call_active:
        actions.append("resume")
    if has_ready and not speaking and not call_active:
        actions.append("play")
    return actions


def _discard(path):
    try:
        os.remove(path)
    except OSError:
        pass

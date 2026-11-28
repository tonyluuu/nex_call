"""开机提示音只在每次开机后响一次。不依赖 Flask，需兼容 Python 3.6。

内核每次开机生成新的 boot_id；响过之后把它记下来，只重启音乐服务时就不会再响。
"""
import os

BOOT_ID_FILE = "/proc/sys/kernel/random/boot_id"


def read_boot_id(path=BOOT_ID_FILE):
    try:
        with open(path, encoding="ascii") as f:
            return f.read().strip()
    except (OSError, ValueError):
        return ""


def already_chimed(path, boot_id):
    """读不到 boot_id 时当作已经响过，免得每次重启服务都响。"""
    if not boot_id:
        return True
    try:
        with open(path, encoding="ascii") as f:
            return f.read().strip() == boot_id
    except (OSError, ValueError):
        return False


def mark_chimed(path, boot_id):
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="ascii") as f:
        f.write(boot_id + "\n")
    os.replace(tmp, path)

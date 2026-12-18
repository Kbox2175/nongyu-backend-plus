#!/usr/bin/env python3
"""模拟「好友给 570 定时发消息」的本地联调脚本。

用法（在仓库根目录运行，自动读取 .env）：

  python scripts/send_friend_messages.py --interval 3
  python scripts/send_friend_messages.py --from 572 --interval 2 --count 5
  python scripts/send_friend_messages.py --from 571 --to 570 --interval 3 --message "压测消息 #{n}"

行为：
  1. 从 .env 读取 DATABASE_URL / AUTH_KEY / APP_SIGNING_KEYS（地址取 --base-url，
     缺省用 http://127.0.0.1:3000）；
  2. 为发信好友在 sessions 表开一个临时 app 会话（scope=app，退出时删除）；
  3. 通过 POST /chat/conversations/direct 确保与 570 的单聊会话存在；
  4. 连接 ws://<host>/chat/ws，握手带 Authorization + NY1 请求签名（与 App 同协议）；
  5. 每 --interval 秒发一条文本消息（走 WS type=send），等 ack/error 后打印；
  6. Ctrl+C 退出时自动关闭连接、删掉临时会话。

注意：聊天发送限流是每用户 60 次/分钟（RATE_LIMIT_PER_MINUTE），
interval 建议 ≥ 2 秒；低于 1 秒会触发「操作过于频繁，请稍后再试」。
"""

import argparse
import base64
import hashlib
import hmac
import json
import os
import secrets
import sys
import time
import uuid

import psycopg
import requests
import websocket

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def load_env():
    env = {}
    path = os.path.join(ROOT, ".env")
    if os.path.exists(path):
        for line in open(path, encoding="utf-8"):
            line = line.strip()
            if line and not line.startswith("#") and "=" in line:
                k, v = line.split("=", 1)
                env[k.strip()] = v.strip()
    return env


def b64u(b: bytes) -> str:
    return base64.urlsafe_b64encode(b).rstrip(b"=").decode()


def b64u_dec(s: str) -> bytes:
    return base64.urlsafe_b64decode(s + "=" * (-len(s) % 4))


def parse_signing_key(env):
    raw = env.get("APP_SIGNING_KEYS", "").strip()
    kid, kb64 = raw.split(",")[0].strip().split(":", 1)
    return kid, b64u_dec(kb64)


def resolve_base_url(env, arg):
    if arg:
        return arg.rstrip("/")
    addr = env.get("ADDR", "").strip()
    if addr.startswith("http://") or addr.startswith("https://"):
        return addr.rstrip("/")
    if addr.startswith(":"):
        return "http://127.0.0.1" + addr
    return "http://127.0.0.1:3000"


def main():
    ap = argparse.ArgumentParser(description="好友向 570 定时发消息（本地联调）")
    ap.add_argument("--from", dest="sender", type=int, default=None,
                    help="发信好友的 user id；缺省取 570 的第一个好友")
    ap.add_argument("--to", dest="target", type=int, default=570, help="收信用户，默认 570")
    ap.add_argument("--interval", type=float, default=5.0, help="发送间隔秒数，默认 5")
    ap.add_argument("--count", type=int, default=0, help="发送条数，0=一直发")
    ap.add_argument("--message", default="【好友测试】来自 {sender} 的第 {n} 条消息",
                    help="消息模板，支持 {n} 序号、{sender} 发信人 id、{target} 收信人 id、{time}")
    ap.add_argument("--base-url", default=None, help="默认 http://127.0.0.1:3000")
    args = ap.parse_args()

    env = load_env()
    dsn = env.get("DATABASE_URL", "")
    auth_key = env.get("AUTH_KEY", "")
    if not dsn or not auth_key or not env.get("APP_SIGNING_KEYS"):
        raise SystemExit("缺少 .env 里的 DATABASE_URL / AUTH_KEY / APP_SIGNING_KEYS")
    base = resolve_base_url(env, args.base_url)
    ws_url = base.replace("https://", "wss://").replace("http://", "ws://") + "/chat/ws"
    kid, sign_key = parse_signing_key(env)

    conn = psycopg.connect(dsn)
    conn.autocommit = True
    cur = conn.cursor()

    sender = args.sender
    if sender is None:
        cur.execute("SELECT friend_id FROM friendships WHERE user_id = %s ORDER BY friend_id LIMIT 1",
                    (args.target,))
        row = cur.fetchone()
        if not row:
            raise SystemExit(f"用户 {args.target} 没有好友，先造数据")
        sender = row[0]

    # 确认是好友关系（服务端发送也会校验）
    cur.execute("SELECT 1 FROM friendships WHERE user_id = %s AND friend_id = %s",
                (args.target, sender))
    if cur.fetchone() is None:
        raise SystemExit(f"{sender} 不是 {args.target} 的好友")

    sid = uuid.uuid4().hex
    exp = int(time.time()) + 86400
    cur.execute(
        """INSERT INTO sessions (id, user_id, scope, device_id, expires_at, created_at)
           VALUES (%s, %s, 'app', 'send-friend-messages', to_timestamp(%s), now())""",
        (sid, sender, exp),
    )
    payload = b64u(json.dumps({"sid": sid, "exp": exp}, separators=(",", ":")).encode())
    token = payload + "." + b64u(hmac.new(auth_key.encode(), payload.encode(), hashlib.sha256).digest())

    def sign_headers(method, path, body=b""):
        ts = str(int(time.time()))
        nonce = secrets.token_urlsafe(16)
        canon = "\n".join([
            "NY1", kid, ts, nonce, method, path, "",
            hashlib.sha256(body).hexdigest(),
        ]) + "\n"
        sig = b64u(hmac.new(sign_key, canon.encode(), hashlib.sha256).digest())
        return {
            "X-Nongyu-Key-Id": kid,
            "X-Nongyu-Timestamp": ts,
            "X-Nongyu-Nonce": nonce,
            "X-Nongyu-Signature": sig,
        }

    try:
        # 1) 确保单聊会话存在（POST /chat/conversations/direct）
        body = json.dumps({"peerId": args.target}).encode()
        hdr = {"Authorization": "Bearer " + token, "Content-Type": "application/json"}
        hdr.update(sign_headers("POST", "/chat/conversations/direct", body))
        r = requests.post(base + "/chat/conversations/direct", data=body, headers=hdr, timeout=20)
        if r.status_code != 200:
            raise SystemExit(f"打开单聊失败：HTTP {r.status_code} {r.text[:300]}")
        conv = r.json()
        conv_id = conv.get("id")
        print(f"单聊会话 id={conv_id} 好友={sender} -> {args.target}  间隔={args.interval}s")

        # 2) 连 WS 并发消息
        ws = None
        sent = 0
        while args.count <= 0 or sent < args.count:
            if ws is None or not ws.connected:
                headers = ["Authorization: Bearer " + token]
                sh = sign_headers("GET", "/chat/ws")
                headers += [f"{k}: {v}" for k, v in sh.items()]
                ws = websocket.create_connection(
                    ws_url, header=headers, timeout=15, suppress_origin=True,
                )
                print("WS 已连接：" + ws_url)

            sent += 1
            text = args.message.format(
                n=sent, sender=sender, target=args.target,
                time=time.strftime("%H:%M:%S"),
            )
            client_msg_id = uuid.uuid4().hex
            frame = {
                "type": "send",
                "conversationId": conv_id,
                "kind": "text",
                "body": text,
                "clientMsgId": client_msg_id,
            }
            ws.send(json.dumps(frame, ensure_ascii=False))

            # 等这条消息的 ack/error（其余事件忽略）
            deadline = time.time() + 10
            acked = False
            while time.time() < deadline:
                ws.settimeout(max(0.5, deadline - time.time()))
                try:
                    raw = ws.recv()
                except websocket.WebSocketTimeoutException:
                    break
                if not raw:
                    print("WS 连接被关闭，准备重连")
                    ws = None
                    break
                try:
                    ev = json.loads(raw)
                except ValueError:
                    continue
                if ev.get("type") == "ack" and ev.get("clientMsgId") == client_msg_id:
                    msg = ev.get("message") or {}
                    print(f"[{time.strftime('%H:%M:%S')}] 已发送 #{sent}: seq={msg.get('seq')} id={msg.get('id')} body={text}")
                    acked = True
                    break
                if ev.get("type") == "error" and ev.get("clientMsgId") == client_msg_id:
                    print(f"[{time.strftime('%H:%M:%S')}] 发送失败 #{sent}: [{ev.get('code')}] {ev.get('message')}")
                    acked = True
                    break
            if not acked:
                print(f"[{time.strftime('%H:%M:%S')}] 未收到 ack #{sent}")

            if args.count <= 0 or sent < args.count:
                time.sleep(max(0.0, args.interval))
    except KeyboardInterrupt:
        print("\n已中断")
    finally:
        try:
            if ws is not None:
                ws.close()
        except Exception:
            pass
        cur.execute("DELETE FROM sessions WHERE id = %s", (sid,))
        conn.close()


if __name__ == "__main__":
    main()

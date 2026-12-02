import os
import sys

import paramiko

PASSWORD = os.environ["KANJIA_SSH_PASS"]
HOST = "192.168.50.20"
REMOTE = "/vol3/@appcenter/minvr/minvr/.venv/lib/python3.12/site-packages/miloco_sdk/libs/linux/x86_64/libmiot_camera_lite.so"
LOCAL = r"C:\Users\nick\AppData\Local\Temp\nvr-audit\libmiot_camera_lite.debug.so"

client = paramiko.SSHClient()
client.set_missing_host_key_policy(paramiko.AutoAddPolicy())
client.connect(HOST, username="nick", password=PASSWORD, timeout=20)

sftp = client.open_sftp()
os.makedirs(os.path.dirname(LOCAL), exist_ok=True)
sftp.get(REMOTE, LOCAL)
sftp.close()
client.close()
print("fetched %s (%d bytes)" % (LOCAL, os.path.getsize(LOCAL)))

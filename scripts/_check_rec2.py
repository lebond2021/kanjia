import os

import paramiko

PASSWORD = os.environ["KANJIA_SSH_PASS"]
HOST = "192.168.50.20"

SCRIPT = r'''
set -u
find /tmp/kjrec2 -name '*.mp4' | sort | head -4 | while read -r f; do
  echo "== $f ($(stat -c%s "$f") bytes)"
  ffprobe -v error -select_streams v:0 \
    -show_entries stream=codec_name,profile,width,height,pix_fmt,r_frame_rate,avg_frame_rate,nb_frames,duration \
    -of default=noprint_wrappers=1 "$f"
  echo "  decode: $(ffmpeg -v error -i "$f" -f null - 2>&1 | head -3 | tr '\n' ' ')"
  echo "  frames: $(ffprobe -v error -count_frames -select_streams v:0 -show_entries stream=nb_read_frames -of csv=p=0 "$f")"
  echo "  keyframes: $(ffprobe -v error -select_streams v:0 -show_entries frame=key_frame -of csv=p=0 "$f" | grep -c '^1$')"
  echo "  boxes: $(python3 - "$f" <<'PY'
import sys
d = open(sys.argv[1], 'rb').read(4096)
print('ftyp' if d[4:8] == b'ftyp' else '?', 'moov' if b'moov' in d else '?', 'hvc1' if b'hvc1' in d else ('hev1' if b'hev1' in d else '?'))
PY
)"
done
echo
echo "-- total --"
du -sh /tmp/kjrec2; find /tmp/kjrec2 -name '*.mp4' | wc -l
'''

client = paramiko.SSHClient()
client.set_missing_host_key_policy(paramiko.AutoAddPolicy())
client.connect(HOST, username="nick", password=PASSWORD, timeout=20)
sftp = client.open_sftp()
with sftp.open("/tmp/check_rec.sh", "w") as fh:
    fh.write(SCRIPT)
sftp.close()

cmd = "echo %r | sudo -S -p '' bash /tmp/check_rec.sh" % PASSWORD
_in, out, err = client.exec_command(cmd, timeout=300)
print(out.read().decode("utf-8", "replace"))
problem = err.read().decode("utf-8", "replace")
if problem.strip() and "password for" not in problem:
    print("[stderr]", problem[:1200])
client.close()

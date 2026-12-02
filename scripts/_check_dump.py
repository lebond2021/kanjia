import os

import paramiko

PASSWORD = os.environ["KANJIA_SSH_PASS"]
HOST = "192.168.50.20"

SCRIPT = r'''
set -u
for f in /tmp/kjprobe/*.265; do
  echo "== $f ($(stat -c%s $f) bytes)"
  ffprobe -v error -select_streams v:0 \
    -show_entries stream=codec_name,profile,width,height,pix_fmt,level \
    -of default=noprint_wrappers=1 "$f" 2>&1 | head -12
  echo "  frames: $(ffprobe -v error -count_frames -select_streams v:0 -show_entries stream=nb_read_frames -of csv=p=0 "$f" 2>&1)"
  echo "  keyframes: $(ffprobe -v error -select_streams v:0 -show_entries frame=key_frame -of csv=p=0 "$f" 2>/dev/null | grep -c '^1$')"
  echo "  first pts: $(ffprobe -v error -select_streams v:0 -show_entries frame=pts_time,pict_type -of csv=p=0 "$f" 2>/dev/null | head -3 | tr '\n' ' ')"
done
echo
echo "-- NAL type histogram (python) --"
python3 - <<'PY'
import glob, collections
for path in sorted(glob.glob('/tmp/kjprobe/*.265')):
    data = open(path, 'rb').read()
    # split Annex-B on 00 00 01
    idx = []
    i = 0
    while True:
        j = data.find(b'\x00\x00\x01', i)
        if j < 0:
            break
        idx.append(j + 3)
        i = j + 3
    hist = collections.Counter()
    first_pts = []
    for k, start in enumerate(idx):
        if start >= len(data):
            continue
        b = data[start]
        typ = (b >> 1) & 0x3F
        hist[typ] += 1
    names = {32: 'VPS', 33: 'SPS', 34: 'PPS', 19: 'IDR_W_RADL', 20: 'IDR_N_LP',
             21: 'CRA', 1: 'TRAIL_R', 0: 'TRAIL_N'}
    print(path, len(data), 'bytes,', len(idx), 'NALs')
    for t, c in sorted(hist.items()):
        print('   type %-2d %-12s %d' % (t, names.get(t, ''), c))
    print('   first NAL types:', [ (data[s] >> 1) & 0x3F for s in idx[:8] ])
PY
'''

client = paramiko.SSHClient()
client.set_missing_host_key_policy(paramiko.AutoAddPolicy())
client.connect(HOST, username="nick", password=PASSWORD, timeout=20)
sftp = client.open_sftp()
with sftp.open("/tmp/check_dump.sh", "w") as fh:
    fh.write(SCRIPT)
sftp.close()

cmd = "echo %r | sudo -S -p '' bash /tmp/check_dump.sh" % PASSWORD
_in, out, err = client.exec_command(cmd, timeout=300)
print(out.read().decode("utf-8", "replace"))
problem = err.read().decode("utf-8", "replace")
if problem.strip() and "password for" not in problem:
    print("[stderr]", problem[:1500])
client.close()

import struct
import sys

path = "/vol5/1000/kanjia/lib/libmiot_camera_lite.so"
data = open(path, "rb").read()
assert data[:4] == b"\x7fELF", "not an ELF"
is64 = data[4] == 2
e_shoff = struct.unpack_from("<Q", data, 0x28)[0]
e_shentsize = struct.unpack_from("<H", data, 0x3A)[0]
e_shnum = struct.unpack_from("<H", data, 0x3C)[0]

dynsym = dynstr = None
for i in range(e_shnum):
    off = e_shoff + i * e_shentsize
    sh_type = struct.unpack_from("<I", data, off + 4)[0]
    sh_offset = struct.unpack_from("<Q", data, off + 0x18)[0]
    sh_size = struct.unpack_from("<Q", data, off + 0x20)[0]
    sh_link = struct.unpack_from("<I", data, off + 0x28)[0]
    if sh_type == 11:  # SHT_DYNSYM
        dynsym = (sh_offset, sh_size, sh_link)
        strtab_off = struct.unpack_from("<Q", data, e_shoff + sh_link * e_shentsize + 0x18)[0]
        strtab_size = struct.unpack_from("<Q", data, e_shoff + sh_link * e_shentsize + 0x20)[0]
        dynstr = data[strtab_off:strtab_off + strtab_size]

names = []
off, size, _ = dynsym
for j in range(size // 24):
    st_name = struct.unpack_from("<I", data, off + j * 24)[0]
    if not st_name:
        continue
    end = dynstr.find(b"\0", st_name)
    names.append(dynstr[st_name:end].decode("utf-8", "replace"))

names.sort()
print("total exported:", len(names))
for n in names:
    print(n)

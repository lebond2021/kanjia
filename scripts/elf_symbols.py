#!/usr/bin/env python3
"""List exported symbols of an ELF64 shared object without binutils, then
verify them with dlopen/dlsym (ctypes).

Usage: elf_symbols.py <path.so> [name ...]
"""
import ctypes
import os
import struct
import sys

SHT_DYNSYM = 11
STB_GLOBAL = 1
STB_WEAK = 2
STT_FUNC = 2


def read_at(fh, off, size):
    fh.seek(off)
    return fh.read(size)


def parse(path):
    with open(path, "rb") as fh:
        head = fh.read(64)
        if head[:4] != b"\x7fELF":
            raise SystemExit("not an ELF file")
        ei_class, ei_data = head[4], head[5]
        if ei_class != 2:
            raise SystemExit("not ELF64 (class=%d)" % ei_class)
        endian = "<" if ei_data == 1 else ">"
        (e_shoff,) = struct.unpack(endian + "Q", head[0x28:0x30])
        e_shentsize, e_shnum, e_shstrndx = struct.unpack(endian + "HHH", head[0x3A:0x40])

        sections = []
        for i in range(e_shnum):
            raw = read_at(fh, e_shoff + i * e_shentsize, 64)
            name, sh_type, _flags, _addr, off, size, link, _info, _align, entsize = struct.unpack(
                endian + "IIQQQQIIQQ", raw)
            sections.append(dict(name=name, type=sh_type, off=off, size=size,
                                 link=link, entsize=entsize))
        if not sections:
            raise SystemExit("no section headers")

        # section name string table
        shstr = read_at(fh, sections[e_shstrndx]["off"], sections[e_shstrndx]["size"])
        for s in sections:
            end = shstr.find(b"\x00", s["name"])
            s["sname"] = shstr[s["name"]:end].decode("latin-1")

        out = []
        for s in sections:
            if s["type"] != SHT_DYNSYM:
                continue
            strtab = sections[s["link"]]
            strs = read_at(fh, strtab["off"], strtab["size"])
            entsize = s["entsize"] or 24
            count = s["size"] // entsize
            blob = read_at(fh, s["off"], s["size"])
            for i in range(count):
                st_name, st_info, st_other, st_shndx, st_value, st_size = struct.unpack(
                    endian + "IBBHQQ", blob[i * entsize:(i + 1) * entsize])
                if st_name == 0:
                    continue
                end = strs.find(b"\x00", st_name)
                name = strs[st_name:end].decode("latin-1")
                bind = st_info >> 4
                typ = st_info & 0xF
                out.append(dict(name=name, bind=bind, type=typ, shndx=st_shndx,
                                value=st_value, size=st_size))
        return out, sections


def main():
    if len(sys.argv) < 2:
        raise SystemExit(__doc__)
    path = sys.argv[1]
    wanted = sys.argv[2:]

    syms, sections = parse(path)
    defined = [s for s in syms if s["shndx"] != 0]
    funcs = [s for s in defined if s["type"] == STT_FUNC and s["bind"] in (STB_GLOBAL, STB_WEAK)]

    print("file       : %s (%d bytes)" % (path, os.path.getsize(path)))
    print("dynsym     : %d entries, %d defined, %d exported funcs" % (len(syms), len(defined), len(funcs)))
    print("sections   : %s" % ", ".join(s["sname"] for s in sections if s["sname"]))

    print("\n-- exported FUNC --")
    for s in sorted(funcs, key=lambda x: x["name"]):
        print("  %-48s bind=%d value=0x%x size=%d" % (s["name"], s["bind"], s["value"], s["size"]))

    if wanted:
        print("\n-- dlsym check --")
        lib = ctypes.CDLL(path)
        missing = []
        for name in wanted:
            try:
                addr = ctypes.cast(getattr(lib, name), ctypes.c_void_p).value
                print("  OK      %-44s 0x%x" % (name, addr or 0))
            except AttributeError:
                missing.append(name)
                print("  MISSING %s" % name)
        if missing:
            print("\nmissing: %s" % " ".join(missing))
            return 1

    print("\n-- C++/rust demangled hints --")
    for s in defined:
        if s["bind"] == STB_GLOBAL and s["type"] == STT_FUNC and not s["name"].startswith("miot_camera"):
            print("  %s" % s["name"])
    return 0


if __name__ == "__main__":
    sys.exit(main())

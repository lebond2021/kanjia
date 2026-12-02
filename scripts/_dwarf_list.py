"""List DWARF CU names, struct names and subprograms matching a keyword."""
import sys
from collections import Counter

from elftools.elf.elffile import ELFFile


def sval(attr):
    if attr is None:
        return None
    v = getattr(attr, "value", attr)
    if isinstance(v, bytes):
        return v.decode("utf-8", "replace")
    return v if isinstance(v, str) else str(v)


path = sys.argv[1]
keyword = sys.argv[2] if len(sys.argv) > 2 else "miot"

with open(path, "rb") as fh:
    elf = ELFFile(fh)
    print("has_dwarf:", elf.has_dwarf_info())
    dwarf = elf.get_dwarf_info()
    cus = list(dwarf.iter_CUs())
    print("compile units:", len(cus))
    structs = Counter()
    funcs = []
    for cu in cus:
        top = cu.get_top_DIE()
        print("  CU:", sval(top.attributes.get("DW_AT_name")), "tag:", top.tag)
        stack = [top]
        while stack:
            die = stack.pop()
            for child in die.iter_children():
                stack.append(child)
                if child.tag in ("DW_TAG_structure_type", "DW_TAG_class_type", "DW_TAG_union_type"):
                    n = sval(child.attributes.get("DW_AT_name"))
                    if n:
                        structs[n] += 1
                elif child.tag == "DW_TAG_subprogram":
                    n = sval(child.attributes.get("DW_AT_name"))
                    if n and keyword in n:
                        funcs.append(n)
    print("\nstruct/class names (%d):" % len(structs))
    for n in sorted(structs):
        print("   ", n)
    print("\nsubprograms matching %r (%d):" % (keyword, len(funcs)))
    for n in sorted(set(funcs)):
        print("   ", n)

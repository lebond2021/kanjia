"""Dump full member layout of selected DWARF structs and enum values."""
import sys

from elftools.elf.elffile import ELFFile

WANT = sys.argv[2].split(",") if len(sys.argv) > 2 else []


def sval(attr):
    if attr is None:
        return None
    v = getattr(attr, "value", attr)
    if isinstance(v, bytes):
        return v.decode("utf-8", "replace")
    return v if isinstance(v, str) else str(v)


def resolve(die, depth=0):
    if depth > 8:
        return "?"
    attr = die.attributes.get("DW_AT_type")
    if attr is None:
        return "void"
    try:
        ref = die.cu.get_DIE_from_refaddr(attr.value)
    except Exception:
        return "?ref"
    tag = ref.tag
    if tag == "DW_TAG_base_type":
        return "%s(%s)" % (sval(ref.attributes.get("DW_AT_name")), ref.attributes.get("DW_AT_byte_size").value)
    if tag == "DW_TAG_pointer_type":
        return resolve(ref, depth + 1) + "*"
    if tag in ("DW_TAG_structure_type", "DW_TAG_union_type", "DW_TAG_class_type"):
        n = sval(ref.attributes.get("DW_AT_name"))
        return "struct " + (n or "<?>")
    if tag == "DW_TAG_typedef":
        return sval(ref.attributes.get("DW_AT_name")) or resolve(ref, depth + 1)
    if tag == "DW_TAG_const_type":
        return "const " + resolve(ref, depth + 1)
    if tag == "DW_TAG_enumeration_type":
        n = sval(ref.attributes.get("DW_AT_name"))
        return "enum " + (n or "<?>")
    if tag == "DW_TAG_array_type":
        count = 0
        for c in ref.iter_children():
            if c.tag == "DW_TAG_subrange_type":
                cu = c.attributes.get("DW_AT_count") or c.attributes.get("DW_AT_upper_bound")
                count = cu.value + (1 if c.attributes.get("DW_AT_upper_bound") else 0) if cu else 0
        return "%s[%d]" % (resolve(ref, depth + 1), count)
    if tag == "DW_TAG_volatile_type":
        return "volatile " + resolve(ref, depth + 1)
    return tag


path = sys.argv[1]
with open(path, "rb") as fh:
    elf = ELFFile(fh)
    dwarf = elf.get_dwarf_info()
    done = set()
    enum_done = set()
    for cu in dwarf.iter_CUs():
        top = cu.get_top_DIE()
        stack = [top]
        while stack:
            die = stack.pop()
            kids = list(die.iter_children())
            stack.extend(kids)
            name = sval(die.attributes.get("DW_AT_name")) if die.attributes.get("DW_AT_name") else None
            if die.tag in ("DW_TAG_structure_type", "DW_TAG_union_type") and name in WANT and name not in done:
                done.add(name)
                size = die.attributes.get("DW_AT_byte_size")
                print("\n=== struct %s  size=%s" % (name, size.value if size else "?"))
                for m in kids:
                    if m.tag != "DW_TAG_member":
                        continue
                    mn = sval(m.attributes.get("DW_AT_name"))
                    loc = m.attributes.get("DW_AT_data_member_location")
                    bit = m.attributes.get("DW_AT_bit_size")
                    bitoff = m.attributes.get("DW_AT_data_bit_offset")
                    print("   +%-4s %-28s %s%s%s" % (
                        loc.value if loc is not None else (bitoff.value if bitoff else "?"),
                        resolve(m), mn,
                        ("  bits=%d" % bit.value) if bit else "",
                        ""))
            if die.tag == "DW_TAG_enumeration_type" and name and name not in enum_done and (
                    not WANT or name in WANT or any(w in name for w in WANT)):
                enum_done.add(name)
                print("\n=== enum %s" % name)
                for e in kids:
                    if e.tag != "DW_TAG_enumerator":
                        continue
                    en = sval(e.attributes.get("DW_AT_name"))
                    ev = e.attributes.get("DW_AT_const_value")
                    print("   %-32s = %s" % (en, ev.value if ev else "?"))

"""Dump DWARF struct layouts + function prototypes for the miot camera library."""
import sys

from elftools.elf.elffile import ELFFile

TARGET_STRUCTS = {"CameraInfo", "CameraConfig", "FrameHeader", "MIoTCameraInfo",
                  "MIoTCameraConfig", "MIoTFrameHeader"}
TARGET_FUNCS = {"miot_camera_init", "miot_camera_new", "miot_camera_start",
                "miot_camera_stop", "miot_camera_free", "miot_camera_status",
                "miot_camera_version", "miot_camera_set_log_handler",
                "miot_camera_register_raw_data", "miot_camera_register_status_changed",
                "miot_camera_update_access_token", "miot_camera_deinit"}


def sval(attr):
    if attr is None:
        return None
    v = getattr(attr, "value", attr)
    if isinstance(v, bytes):
        return v.decode("utf-8", "replace")
    if isinstance(v, str):
        return v
    return str(v)


def resolve(die, depth=0):
    if depth > 6:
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
        return sval(ref.attributes.get("DW_AT_name")) or "base"
    if tag == "DW_TAG_pointer_type":
        return resolve(ref, depth + 1) + "*"
    if tag in ("DW_TAG_structure_type", "DW_TAG_union_type", "DW_TAG_class_type"):
        name = sval(ref.attributes.get("DW_AT_name"))
        return ("struct " + name) if name else "struct<?>"
    if tag == "DW_TAG_typedef":
        name = sval(ref.attributes.get("DW_AT_name"))
        return name or resolve(ref, depth + 1)
    if tag == "DW_TAG_const_type":
        return "const " + resolve(ref, depth + 1)
    if tag == "DW_TAG_enumeration_type":
        name = sval(ref.attributes.get("DW_AT_name"))
        return ("enum " + name) if name else "enum<?>"
    if tag == "DW_TAG_array_type":
        return resolve(ref, depth + 1) + "[]"
    if tag == "DW_TAG_volatile_type":
        return "volatile " + resolve(ref, depth + 1)
    return tag


def walk(die):
    yield die
    for child in die.iter_children():
        yield from walk(child)


def main():
    path = sys.argv[1]
    with open(path, "rb") as fh:
        elf = ELFFile(fh)
        if not elf.has_dwarf_info():
            print("no dwarf")
            return 1
        dwarf = elf.get_dwarf_info()
        seen_structs = set()
        seen_funcs = set()
        for cu in dwarf.iter_CUs():
            top = cu.get_top_DIE()
            unit = sval(top.attributes.get("DW_AT_name")) or "?"
            for die in walk(top):
                if die.tag in ("DW_TAG_structure_type", "DW_TAG_class_type"):
                    n = sval(die.attributes.get("DW_AT_name"))
                    if not n or n not in TARGET_STRUCTS or n in seen_structs:
                        continue
                    seen_structs.add(n)
                    size = die.attributes.get("DW_AT_byte_size")
                    print("\nstruct %s  size=%s  (cu=%s)" % (n, size.value if size else "?", unit))
                    for m in die.iter_children():
                        if m.tag != "DW_TAG_member":
                            continue
                        mn = sval(m.attributes.get("DW_AT_name"))
                        loc = m.attributes.get("DW_AT_data_member_location")
                        off = loc.value if loc is not None else "?"
                        print("   +%-4s %-26s %s" % (off, resolve(m), mn))
                elif die.tag == "DW_TAG_subprogram":
                    n = sval(die.attributes.get("DW_AT_name"))
                    if not n or n not in TARGET_FUNCS or n in seen_funcs:
                        continue
                    seen_funcs.add(n)
                    params = []
                    for p in die.iter_children():
                        if p.tag == "DW_TAG_formal_parameter":
                            pn = sval(p.attributes.get("DW_AT_name"))
                            params.append("%s %s" % (resolve(p), pn or ""))
                    print("\n%s %s(%s)" % (resolve(die), n, ", ".join(params)))
    return 0


if __name__ == "__main__":
    sys.exit(main())

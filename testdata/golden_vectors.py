#!/usr/bin/env python3
"""独立复核 testdata/golden_vectors.json 里的黄金向量。

这份脚本刻意不依赖 Go 库：它按协议规则（位域 MSB 优先 / 非位域字段写前对齐 /
条件字段不成立时不占字节 / count 驱动的数组逐元素写出 / endian= 指定端序）
重新拼出期望字节，再和 JSON 里登记的 expected_hex 比对。

用途：跨语言对拍时可以把它当成「另一种语言的参考实现」，
      新增语言（Rust deku / C / Python）时照着它再写一遍即可对齐基线。

用法：
    python3 testdata/golden_vectors.py [golden_vectors.json]

退出码 0 表示全部向量复核通过。
"""

import json
import os
import sys

DEFAULT_PATH = os.path.join(os.path.dirname(os.path.abspath(__file__)), "golden_vectors.json")


def tag_options(tag):
    """把 `deku:"bits=4,endian=big"` 拆成 {"bits": "4", "endian": "big"}。"""
    inner = tag
    if inner.startswith("deku:"):
        inner = inner[len("deku:"):].strip()
        if inner.startswith('"') and inner.endswith('"'):
            inner = inner[1:-1]
    opts = {}
    for part in inner.split(","):
        part = part.strip()
        if not part:
            continue
        if "=" in part:
            key, value = part.split("=", 1)
            opts[key.strip()] = value.strip()
        else:
            opts[part] = ""
    return opts


def parse_uint(text):
    text = text.strip()
    if text.lower().startswith("0x"):
        return int(text[2:], 16)
    return int(text, 10)


class BitWriter:
    """MSB 优先的位流写入器。"""

    def __init__(self):
        self.out = bytearray()
        self.buf = 0
        self.count = 0

    def align(self):
        """把当前字节剩余的位补零并输出（对齐到字节边界）。"""
        if self.count:
            self.out.append(self.buf)
            self.buf = 0
            self.count = 0

    def write_bits(self, value, bits):
        for i in range(bits - 1, -1, -1):
            self.buf = ((self.buf << 1) | ((value >> i) & 1)) & 0xFF
            self.count += 1
            if self.count == 8:
                self.out.append(self.buf)
                self.buf = 0
                self.count = 0

    def write_uint(self, value, size, little):
        self.align()
        order = range(size - 1, -1, -1) if not little else range(size)
        for i in order:
            self.out.append((value >> (8 * i)) & 0xFF)

    def write_bytes(self, raw):
        self.align()
        self.out.extend(raw)

    def bytes(self):
        self.align()
        return bytes(self.out)


def encode_fields(fields):
    """按字段描述拼出字节。"""
    values = {f["name"]: f["value"] for f in fields}
    writer = BitWriter()

    for field in fields:
        opts = tag_options(field.get("tag", ""))
        ftype = field["type"]

        # 条件字段：条件不成立时一个字节都不占。
        if "cond" in opts:
            if values.get(opts["cond"], "true") == "false":
                continue

        if "bits" in opts:
            bits = int(opts["bits"])
            if ftype == "bool":
                value = 1 if field["value"] == "true" else 0
            else:
                value = parse_uint(field["value"])
                if value >= (1 << bits):
                    raise ValueError("value %s does not fit in %d bits" % (field["value"], bits))
            writer.write_bits(value, bits)
            continue

        little = opts.get("endian") == "little"

        if ftype == "[]byte":
            writer.write_bytes(bytes.fromhex(field["value"]))
        elif ftype == "[]uint16":
            for part in field["value"].split(","):
                writer.write_uint(parse_uint(part), 2, little)
        elif ftype == "uint8":
            writer.write_uint(parse_uint(field["value"]), 1, little)
        elif ftype == "uint16":
            writer.write_uint(parse_uint(field["value"]), 2, little)
        elif ftype == "uint32":
            writer.write_uint(parse_uint(field["value"]), 4, little)
        elif field.get("fields"):
            writer.write_bytes(encode_fields(field["fields"]))
        else:
            raise ValueError("unhandled field %s of type %s" % (field["name"], ftype))

    return writer.bytes()


def main(argv):
    path = argv[1] if len(argv) > 1 else DEFAULT_PATH
    with open(path, "r", encoding="utf-8") as fp:
        doc = json.load(fp)

    failures = 0
    for vector in doc["vectors"]:
        want = bytes.fromhex(vector["expected_hex"])
        if len(want) != vector["expected_length"]:
            print("FAIL %-24s expected_length=%d, hex decodes to %d bytes"
                  % (vector["name"], vector["expected_length"], len(want)))
            failures += 1
            continue
        try:
            got = encode_fields(vector["fields"])
        except Exception as exc:  # noqa: BLE001 - 复核脚本，错误直接报出来
            print("FAIL %-24s %s" % (vector["name"], exc))
            failures += 1
            continue
        if got != want:
            print("FAIL %-24s got %s, want %s"
                  % (vector["name"], got.hex(), vector["expected_hex"]))
            failures += 1
            continue
        print("ok   %-24s %s (%d bytes) %s"
              % (vector["name"], vector["expected_hex"], len(want), vector["description_zh"]))

    if failures:
        print("%d/%d vectors failed" % (failures, len(doc["vectors"])))
        return 1
    print("all %d vectors verified" % len(doc["vectors"]))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))

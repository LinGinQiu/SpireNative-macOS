"""Build trusted C integer tables from a verified v9 layout."""
import hashlib
import sys
from pathlib import Path
import numpy as np
src,dst=map(Path,sys.argv[1:3])
namespace=sys.argv[3] if len(sys.argv)>3 else ""
assert not namespace or namespace.isidentifier()
with np.load(src,allow_pickle=False) as z:
    arrays={k:np.ascontiguousarray(z[k],dtype="<i8") for k in ("P","prog","progn","poly")}
    p=arrays["P"]
    assert p[0]==len(p) and p[1]==9 and p[2]==32 and arrays["prog"].size==int(p[3])*32
    hdr=["#pragma once","#include <cstdint>","// Generated from the pinned tokenizer layout by freeze_layout.py.",
         f'// Layout payload SHA-256: {hashlib.sha256(b"".join(v.tobytes() for v in arrays.values())).hexdigest()}']
    if namespace:
        hdr.append(f"namespace {namespace} {{")
    for key,v in arrays.items():
        hdr.append("static constexpr int64_t "+key+"[]={")
        a=[str(int(x)) for x in v.ravel()]
        hdr.extend(",".join(a[i:i+24])+"," for i in range(0,len(a),24))
        hdr.append("};")
    if namespace:
        hdr.append("}")
dst.write_text("\n".join(hdr)+"\n")

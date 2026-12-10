"""Extract the pinned MIT SpireNet v9 integer kernels as a plain C ABI.
Developer generation only; no Python in the generated C. Never run v9 on v12 parameters.
"""
from pathlib import Path
import hashlib
import re
import sys
src=Path(sys.argv[1]).read_bytes()
want=sys.argv[3]
if hashlib.sha256(src).hexdigest()!=want: raise SystemExit("source digest mismatch")
s=src.decode()
def span(a,b): return s[s.index(a):s.index(b)]
constants=span("#define NATIVE_VERSION","typedef struct {")
p=s.index("static inline int16_t sat16")
q=s.index("/* encode_plan(")
core=s[p:q]
helper=span("/* Isolate opt-in work","static PyObject *encode_fill")
def kernel(name,N,end):
    a=s.index(f"static PyObject *{name}(")
    b=s.index(end,a)
    t=s[a:b]
    rows=t[t.index("    {\n        const int32_t *W"):t.index("    Py_INCREF(Py_None);")]
    return f"int spire_v9_{name}(SpireBuffer *bs, size_t count) {{\n    if (count!={N}) return -1;\n"+rows+"    return 0;\ndone:\n    return -1;\n}\n"
plan=kernel("encode_plan",7,"/* Isolate opt-in work")
fill=kernel("encode_fill",16,"/* collate_fill")
out='''/* Adapted from YuuLuo / SpireNet v2.1, MIT; see LICENSE-SpireNet.txt.
 * Only developer replay of validated public observations with trusted pinned metadata.
 * Preserves upstream v9 core arithmetic and layout; never accept unauthenticated params.
 */
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
typedef struct { struct { void *buf; size_t len; } b; } SpireBuffer;
#define PyErr_SetString(ignored, msg) do { fprintf(stderr,"%s\\n",(msg)); } while(0)
#define PyErr_Format(ignored, ...) do { fprintf(stderr,__VA_ARGS__); fputc('\\n',stderr); } while(0)
'''+constants+core+plan+helper+fill
if re.search(r"PyObject|Py_buffer|PyArg|Py_INCREF|Python.h|numpy/array",out): raise SystemExit("Python dependency in generated core")
Path(sys.argv[2]).write_text(out)

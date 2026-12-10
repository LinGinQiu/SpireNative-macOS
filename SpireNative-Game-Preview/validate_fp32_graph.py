"""Developer-only: export a pinned SpireNet v2.1 FP32 checkpoint and compare CPU outputs."""
import argparse,dataclasses,hashlib,json,struct,subprocess,sys,zipfile
from pathlib import Path

def check(ok,msg):
    if not ok: raise ValueError(msg)

def native_v9_layout(tok):
    """Project the pinned v12 parameter block onto the existing Calc3/PubV2 C ABI."""
    import numpy as np
    from spire import tokenize as t

    config = tok.config
    check(not (config.calc5_inputs or config.calc6_inputs or config.calc6r6_inputs),
          "v9 kernel cannot encode Calc5+ inputs")
    p, program, counts, lookup = t._native_params(tok)
    check(tuple(p[:4]) == (344, 12, 32, 39), "unexpected v12 native ABI")
    # These spans are the fields before NP_NCOLS and from NP_MEND_TARGET
    # through the end of the PubV2 block in the pinned v12 layout.
    check(np.array_equal(p[97:125], t._NCOLS_A28)
          and np.array_equal(p[132:166], t._SEG_TABS_C6R6), "unexpected v12 table layout")
    p9 = np.concatenate((p[:97], t._NCOLS_A28, t._SEG_TABS_PV2,
                         [t._TAB_ENT[table] for table in t._SEG_TABS_PV2], p[200:295]))
    check(len(p9) == 274 and int(t.Ent.PUB_PARENT_MENU) == 31, "unexpected v9 table layout")
    p9[:4] = (274, 9, 32, 32)
    return p9, program[:32 * 32], counts[:32], lookup

def main():
    p=argparse.ArgumentParser(description=__doc__)
    for key in ("work","capture","out"): p.add_argument(key,type=Path)
    p.add_argument("--dynamo", action="store_true")
    p.add_argument("--pad", action="store_true")
    p.add_argument("--shape", type=int, nargs=6, metavar=("T","A","K","V","M","E"),
                   help="explicit maximum token, action, child, variable, row and edge counts")
    p.add_argument("--extra-obs", type=Path, action="append", default=[])
    p.add_argument("--role", default="ironclad")
    p.add_argument("--models-dir", type=Path)
    a=p.parse_args()
    d=a.work.resolve(); out=a.out.resolve()
    up=d/"upstream"
    commit=subprocess.check_output(["git","-C",str(up),"rev-parse","HEAD"],text=True).strip()
    check(commit=="66b1322b3075e1e424f16dd48362c735d384dc7e","wrong upstream commit")
    audit=Path(__file__).resolve().parent.parent/"SpireNative-Model-Downloader"/"model-audit.json"
    role=json.loads(audit.read_text())[a.role]
    ckpt=(a.models_dir or d)/role["filename"]
    with ckpt.open("rb") as f: check(hashlib.file_digest(f,"sha256").hexdigest()==role["sha256"],"wrong checkpoint")
    is_capture=zipfile.is_zipfile(a.capture)
    if is_capture:
        with zipfile.ZipFile(a.capture) as z:
            check(len(z.infolist())==2 and set(z.namelist())=={"first-combat.obs.bin","capture.json"}
                  and all(x.file_size<4<<20 for x in z.infolist()),"bad archive")
            obs=z.read("first-combat.obs.bin")
            check(hashlib.sha256(obs).hexdigest()==json.loads(z.read("capture.json"))["obs_sha256"],"mismatched capture")
    else:
        obs=a.capture.read_bytes()
    sha=hashlib.sha256(obs).hexdigest()
    shape_sizes=a.shape or ([64,32,256,128,512,256] if a.pad else None)
    if shape_sizes is not None:
        check(all(n>0 for n in shape_sizes),"shape dimensions must be positive")
    sys.path.insert(0,str(up/"server"))
    import numpy as np
    import onnx
    import onnxruntime as ort
    import torch
    from infer import AdvisorEngine
    from spire.proto import parse_frame,frame_problems,fnv1a32
    from spire.schema import Kind,Table,CreatureCol,G,SeatCol
    torch.set_num_threads(1);torch.set_num_interop_threads(1)
    engine=AdvisorEngine(ckpt,device="cpu",vocab_dir=up/"vocab",ux_guard=True)
    model_character=engine.model.effective_character
    check(engine.model.reset_flags==role["reset_flags"] and model_character==role["model_character"],"unexpected model metadata")
    character_id=engine.model.vocab.id("character",model_character)
    def encode(payload):
        frame=parse_frame(payload,verify_hashes=True)
        errors=frame_problems(frame)
        seats=frame.table(Table.SEATS)
        check(not errors and frame.is_obs and frame.hdraw is None and Kind.MAP<=frame.kind<=Kind.CRYSTAL
              and frame.n_seats==1 and len(seats)==1 and seats[0,SeatCol.CHARACTER_ID]==character_id
              and frame.gvals[G.GAME_MODE]==3,f"unsupported frame: {errors}")
        batch=engine.model.tok.encode_batch([frame],sort=True)
        # Match the upstream cold-session tracker observation before collate.
        st=engine._new_trackers()
        if st.history is not None:
            batch.history[0]=st.history.observe(frame)
        if st.cycle is not None:
            st.cycle.observe(frame,batch.sample(0))
        tok=engine.model.tok
        natural=tok.collate_encoded(batch,0,1)
        if shape_sizes is None:
            return frame,natural,natural
        tokens,actions,kids,vars_,rows,edges=shape_sizes
        shape=dataclasses.replace(tok.shape_encoded(batch,0,1),tokens=tokens,actions=actions,kids=kids,
                                  vars=vars_,rows=rows,edges=edges)
        check(shape.fits(tok.shape_encoded(batch,0,1)),f"frame exceeds model input capacity {shape}")
        return frame,tok.collate_encoded(batch,0,1,shape=shape),natural
    f,b,bnat=encode(obs)
    # Independent input on the same graph: change a real enemy's current HP by one,
    # maintaining semantic/format invariants and updating only that table digest.
    mut=bytearray(obs)
    directory=320+int(Table.CREATURES)*20
    _,nr,nc,off,_=struct.unpack_from("<IIIII",mut,directory)
    for row in range(nr):
        pos=off+row*nc*4
        seat,hp=struct.unpack_from("<i",mut,pos+int(CreatureCol.SEAT)*4)[0],struct.unpack_from("<i",mut,pos+int(CreatureCol.HP)*4)[0]
        if seat<0 and hp>1:
            for col in (CreatureCol.HP,CreatureCol.HP_DISPLAY):
                at=pos+int(col)*4; old=struct.unpack_from("<i",mut,at)[0]
                if old>1: struct.pack_into("<i",mut,at,old-1)
            break
    else: raise ValueError("no suitable enemy")
    struct.pack_into("<I",mut,directory+16,fnv1a32(memoryview(mut)[off:off+nr*nc*4])&0xffffffff)
    f2,b2,b2nat=encode(bytes(mut))
    b0={k:v for k,v in b.items() if isinstance(v,torch.Tensor)}
    b1={k:v for k,v in b2.items() if isinstance(v,torch.Tensor)}
    keys=tuple(b0)
    outkeys=("logits","value","pwin_logit","floors_pred","hp_pred")
    class Score(torch.nn.Module):
        def __init__(self,net):
            super().__init__(); self.net=net
        def forward(self,*args):
            result=self.net(dict(zip(keys,args)))
            return tuple(result[k] for k in outkeys)
    model=Score(engine.model.net).eval()
    out.mkdir(exist_ok=False)
    path=out/(f"{a.role}-fp32.onnx" if a.shape else f"{a.role}-first-bucket-fp32.onnx")
    args=tuple(b0.values())
    print([(k,list(v.shape),str(v.dtype)) for k,v in b0.items()],flush=True)
    with torch.no_grad():
        original=[x.detach().cpu().numpy() for x in model(*args)]
        different=[x.detach().cpu().numpy() for x in model(*(b1[k] for k in keys))]
        # TorchScript 2.5 cannot trace the boolean scalar scatter_ overload.
        # A bool src tensor with the same value at each index is semantically equivalent.
        scatter=torch.Tensor.scatter_
        def traceable_scatter(self, dim, idx, src, *args, **kwargs):
            if isinstance(src,bool):
                src=(torch.ones_like if src else torch.zeros_like)(idx,dtype=self.dtype)
            return scatter(self,dim,idx,src,*args,**kwargs)
        logical_and=torch.Tensor.__and__
        logical_or=torch.Tensor.__or__
        def trace_and(a,b):
            if isinstance(b,bool): return logical_and(a,torch.ones_like(a) if b else torch.zeros_like(a))
            return logical_and(a,b)
        def trace_or(a,b):
            if isinstance(b,bool): return logical_or(a,torch.ones_like(a) if b else torch.zeros_like(a))
            return logical_or(a,b)
        embedding_bag=torch.nn.functional.embedding_bag
        def trace_bag(ids,table,*args,**kw):
            if not args and kw=={"mode":"sum","padding_idx":0} and ids.ndim==2:
                return table[ids].masked_fill((ids==0).unsqueeze(-1),0.0).sum(dim=1)
            return embedding_bag(ids,table,*args,**kw)
        from torch.onnx import symbolic_helper as sh
        @sh.parse_args("v","i","v","v","f")
        def index_add_onnx(g,x,dim,index,src,alpha=1.0):
            dims=sh._get_tensor_rank(src)
            if dims is None: raise ValueError("unknown scatter rank")
            dim=dim%dims
            axes=g.op("Constant",value_t=torch.tensor([i for i in range(dims) if i!=dim],dtype=torch.int64))
            broad=g.op("Unsqueeze",index,axes) if dims>1 else index
            broad=g.op("Expand",broad,g.op("Shape",src))
            if alpha!=1:
                scale=g.op("Constant",value_t=torch.tensor(alpha))
                src=g.op("Mul",src,g.op("CastLike",scale,src))
            if dim==0:
                ax=g.op("Constant",value_t=torch.tensor([1],dtype=torch.int64))
                return g.op("ScatterND",x,g.op("Unsqueeze",index,ax),src,reduction_s="add")
            return g.op("ScatterElements",x,broad,src,axis_i=dim,reduction_s="add")
        @sh.parse_args("v","i","v","v")
        def index_copy_onnx(g,x,dim,index,src):
            dims=sh._get_tensor_rank(src)
            if dims is None: raise ValueError("unknown scatter rank")
            dim=dim%dims
            axes=g.op("Constant",value_t=torch.tensor([i for i in range(dims) if i!=dim],dtype=torch.int64))
            broad=g.op("Unsqueeze",index,axes) if dims>1 else index
            if dim==0:
                ax=g.op("Constant",value_t=torch.tensor([1],dtype=torch.int64))
                return g.op("ScatterND",x,g.op("Unsqueeze",index,ax),src)
            return g.op("ScatterElements",x,g.op("Expand",broad,g.op("Shape",src)),src,axis_i=dim)
        torch.onnx.register_custom_op_symbolic("aten::index_add",index_add_onnx,18)
        torch.onnx.register_custom_op_symbolic("aten::index_copy",index_copy_onnx,18)
        torch.nn.functional.embedding_bag=trace_bag
        torch.Tensor.scatter_=traceable_scatter
        torch.Tensor.__and__=trace_and
        torch.Tensor.__or__=trace_or
        graph_infer=torch._C._jit_pass_onnx_graph_shape_type_inference
        # Validate the graph independently with ONNX Checker and ORT instead of
        # the legacy TorchScript whole-graph shape inference pass.
        torch._C._jit_pass_onnx_graph_shape_type_inference=lambda *args: None
        try:
            torch.onnx.export(model,args,str(path),opset_version=18,input_names=list(keys),output_names=list(outkeys),
                              do_constant_folding=False,dynamo=a.dynamo,fallback=False)
        finally:
            torch._C._jit_pass_onnx_graph_shape_type_inference=graph_infer
            torch.Tensor.scatter_=scatter
            torch.Tensor.__and__=logical_and
            torch.Tensor.__or__=logical_or
            torch.nn.functional.embedding_bag=embedding_bag
            torch.onnx.unregister_custom_op_symbolic("aten::index_add",18)
            torch.onnx.unregister_custom_op_symbolic("aten::index_copy",18)
    m=onnx.load(path)
    inferred=onnx.shape_inference.infer_shapes(m)
    types={i.name:i.type.tensor_type.elem_type for i in list(inferred.graph.value_info)+list(inferred.graph.input)}
    # ORT CPU lacks int16 Equal in this runtime version; widening both operands
    # of an integer equality is lossless. Preserve all serialized FP32 weights.
    widened=[]
    for node in m.graph.node:
        if node.op_type=="Equal" and types.get(node.input[0])==types.get(node.input[1])==onnx.TensorProto.INT16:
            for i in (0,1):
                name=node.output[0]+f"/widened{i}"
                widened.append(onnx.helper.make_node("Cast",[node.input[i]],[name],to=onnx.TensorProto.INT32))
                node.input[i]=name
        if node.op_type=="Where" and types.get(node.input[1])==types.get(node.input[2])==onnx.TensorProto.BOOL:
            # ORT 1.20 CPU also lacks boolean Where, used by Fool mechanics.
            cond, yes, no = node.input
            result = node.output[0]
            wides = (
                onnx.helper.make_node("Not", [cond], [result+"/not"]),
                onnx.helper.make_node("And", [cond, yes], [result+"/yes"]),
                onnx.helper.make_node("And", [result+"/not", no], [result+"/no"]),
                onnx.helper.make_node("Or", [result+"/yes", result+"/no"], [result]),
            )
            widened.extend(wides)
        elif node.op_type=="Where" and types.get(node.input[1])==types.get(node.input[2])==onnx.TensorProto.INT16:
            result=node.output[0]
            for i in (1,2):
                name=result+f"/widened{i}"
                widened.append(onnx.helper.make_node("Cast",[node.input[i]],[name],to=onnx.TensorProto.INT32))
                node.input[i]=name
            node.output[0]=result+"/wider"
            widened.append(node)
            widened.append(onnx.helper.make_node("Cast",[node.output[0]],[result],to=onnx.TensorProto.INT16))
        else:
            widened.append(node)
    del m.graph.node[:]
    m.graph.node.extend(widened)
    compiled_shape=shape_sizes or dataclasses.astuple(engine.model.tok.shape_encoded(
        engine.model.tok.encode_batch([f],sort=True),0,1
    ))[1:]
    _,_,compiled_kids,compiled_vars,_,_=compiled_shape
    layout=native_v9_layout(engine.model.tok)
    np.savez(out/"token-layout.npz",**dict(zip(("P","prog","progn","poly"),layout)))
    onnx.helper.set_model_props(m,{p.key:p.value for p in m.metadata_props} | {
        "spire.kid_slots":str(compiled_kids),"spire.var_slots":str(compiled_vars),
        "spire.character_id":str(character_id),
    })
    onnx.save(m,path)
    check(not any(t.data_type in (onnx.TensorProto.FLOAT16,onnx.TensorProto.BFLOAT16) for t in m.graph.initializer),
          "model reduced precision")
    check(not any(n.op_type in ("QuantizeLinear","DequantizeLinear","QLinearMatMul") for n in m.graph.node),
          "model unexpectedly quantized")
    onnx.checker.check_model(m)
    opt=ort.SessionOptions()
    opt.intra_op_num_threads=1;opt.inter_op_num_threads=1
    session=ort.InferenceSession(str(path),sess_options=opt,providers=["CPUExecutionProvider"])
    names=[i.name for i in session.get_inputs()]
    def cmp(frame,inputs,expected):
        check(all(np.isfinite(x).any() for x in expected),"expected no wholly invalid output")
        got=session.run(None,{n:inputs[n].detach().numpy() for n in names})
        errors={}
        for k,x,y in zip(outkeys,got,expected):
            check(x.shape==y.shape and np.array_equal(np.isfinite(x),np.isfinite(y)),f"{k}: shape or mask")
            use=np.isfinite(y)
            errors[k]=float(np.max(np.abs(x[use]-y[use]),initial=0))
        check(max(errors.values())<=2e-4,f"graph parity fail {errors}")
        rank=lambda x:np.argsort(-x[0,:frame.n_actions]).tolist()
        check(rank(got[0])==rank(expected[0]),"rank changed")
        return errors,rank(got[0]),got
    err,rank,got=cmp(f,b0,original)
    err2,rank2,got2=cmp(f2,b1,different)
    check(not np.array_equal(got[0],got2[0]),"different frame was not reflected in output")
    def natural_parity(frame,padded,natural):
        with torch.no_grad():
            x=[v.detach().numpy() for v in model(*(natural[k] for k in keys))]
        take=min(frame.n_actions,x[0].shape[1])
        v=padded[0][0,:take];w=x[0][0,:take]
        check(np.array_equal(np.isfinite(v),np.isfinite(w)),"padded mask drift")
        mask=np.isfinite(w)
        errors={"logits":float(np.max(abs(v[mask]-w[mask]),initial=0))}
        errors.update({k:float(np.max(abs(y-z))) for k,y,z in zip(outkeys[1:],padded[1:],x[1:])})
        check(max(errors.values())<2e-4,f"padding changed model output: {errors}")
        return errors
    natural_real=natural_parity(f,got,bnat)
    natural_perturbed=natural_parity(f2,got2,b2nat)
    extra=[]
    for sample in a.extra_obs:
        bf,bb,bn=encode(sample.read_bytes())
        raw={k:v for k,v in bb.items() if isinstance(v,torch.Tensor)}
        with torch.no_grad(): reference=[z.detach().numpy() for z in model(*(raw[k] for k in keys))]
        err3,r3,got3=cmp(bf,raw,reference)
        p3=natural_parity(bf,got3,bn)
        extra.append(dict(obs=sample.name,actions=bf.n_actions,legal_rank=r3,error=err3,natural_shape_error=p3,
                          real_rows=bn["types"].numel()))
    # Store the normalized graph input outside of shipping assets, for the C++ harness.
    np.savez(out/"native-test-input.npz",**{n:b0[n].numpy() for n in names})
    np.savez(out/"native-test-reference.npz",**dict(zip(outkeys,original)))
    evidence=dict(character=model_character,reset_flags=engine.model.reset_flags,
                  allowed_n_tables=engine.model.allowed_n_tables,checkpoint_sha256=role["sha256"],
                  graph_bytes=path.stat().st_size,initializers=len(m.graph.initializer),
                  graph_fp32_initializers=sum(t.data_type==onnx.TensorProto.FLOAT for t in m.graph.initializer),
                  obs_sha256=sha,validation_input=("capture" if is_capture else "raw fixture"),upstream=commit,
                  shape=(shape_sizes if shape_sizes else "natural fixture shape"),
                  real_error=err,real_rank=rank,perturbed_error=err2,perturbed_rank=rank2,onnx_opset=18,
                  natural_shape_real_error=natural_real,natural_shape_perturbed_error=natural_perturbed,extra_frames=extra,
                  limitations="Tokenizer and collation outside the graph. Fixed input capacities. Fixture comparison only.")
    (out/"evidence.json").write_text(json.dumps(evidence,indent=2)+"\n")
    print(json.dumps(evidence,indent=2))
if __name__=="__main__": main()

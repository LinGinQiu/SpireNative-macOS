// Score a Standard solo observation with its native FP32 graph.
#include <onnxruntime_cxx_api.h>
#include <onnxruntime_session_options_config_keys.h>
#include "ironclad_layout.hpp"
#include "silent_layout.hpp"
#include "defect_layout.hpp"
#include <algorithm>
#include <array>
#include <chrono>
#include <cmath>
#include <cstdint>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iomanip>
#include <iostream>
#include <limits>
#include <memory>
#include <string>
#include <stdexcept>
#include <thread>
#include <vector>
#if defined(__APPLE__) && defined(__aarch64__)
#include <sys/sysctl.h>
#endif
#ifdef _WIN32
#include <cstdio>
#include <fcntl.h>
#include <io.h>
#endif

extern "C" {
struct SpireBuffer{struct{void* buf;size_t len;} b;};
int spire_v9_encode_plan(SpireBuffer*,size_t);
int spire_v9_encode_fill(SpireBuffer*,size_t);
int spire_collate_one(const int64_t*,const int8_t*,const int16_t*,const int16_t*,const int16_t*,const int16_t*,
                      int64_t,int64_t,int64_t,int64_t,int64_t,int64_t,int64_t,int64_t,int64_t,
                      int64_t*,int16_t*,int64_t*,int64_t*,int64_t*,uint8_t*,uint8_t*,uint8_t*,uint8_t*,int64_t*);
}
static void need(bool ok,const char* msg){if(!ok)throw std::runtime_error(msg);}
template<class T> static SpireBuffer b(const T* a,size_t n){
    return {{const_cast<T*>(a),n*sizeof(T)}};
}
template<class T,size_t N> static SpireBuffer b(const T (&a)[N]){return b(a,N);}
template<class T> static SpireBuffer b(const std::vector<T>& a){return b(a.data(),a.size());}
constexpr int64_t D=32,H=197;
constexpr int64_t maxTokenSlots=2048,maxTableRows=16384;
struct Shape {
    int64_t tokens=0,actions=0,kids=0,vars=0,rows=0,edges=0;
    bool fits(const Shape& capacity) const {
        return tokens<=capacity.tokens && actions<=capacity.actions && kids<=capacity.kids &&
               vars<=capacity.vars && rows<=capacity.rows && edges<=capacity.edges;
    }
};
static std::vector<int32_t> input(const std::filesystem::path& path){
    std::ifstream f(path,std::ios::binary|std::ios::ate);
    need(bool(f),"cannot open OBS");
    auto n=f.tellg();
    need(n>=640 && n<=262144 && n%4==0,"invalid OBS length");
    std::vector<int32_t> w(size_t(n)/4);
    f.seekg(0);
    need(bool(f.read(reinterpret_cast<char*>(w.data()),n)),"short OBS read");
    return w;
}
static unsigned fnv(const uint8_t* p,size_t n){unsigned h=2166136261u;for(size_t i=0;i<n;++i)h=(h^p[i])*16777619u;return h;}

struct TokenLayout {
    int tables;
    SpireBuffer params, program, counts, lookup;
};

static TokenLayout tokenizer_for(int character){
    switch(character){
        case 2: return {21,b(defect::P),b(defect::prog),b(defect::progn),b(defect::poly)};
        case 10: return {20,b(silent::P),b(silent::prog),b(silent::progn),b(silent::poly)};
        case 4: case 5: case 6: case 8:
            return {27,b(P),b(prog),b(progn),b(poly)};
        default: throw std::runtime_error("unknown graph character");
    }
}

static void validate_obs(const std::vector<int32_t>& w,int character,int tables){
    const size_t n=w.size()*4;
    need(uint32_t(w[0])==0x424f5053 && w[1]==1 && w[2]==1 && size_t(w[7])==n && w[9]==64,"bad OBS header");
    need(uint32_t(w[3])==0x82d83fd5 && uint32_t(w[4])==0x94be17d6,"unsupported vocabulary or catalog");
    need((w[8]==tables || (tables==27 && w[8]==25)) &&
         (w[10]&3)==0 && w[11]==0 && w[12]>=1 && w[12]<=maxTokenSlots,
         "unsupported tables, result or legal action count");
    const int32_t* g=w.data()+16;
    need(g[0]>=1 && g[0]<=12 && g[2]==1 && g[7]==3,"only Standard solo decisions");
    constexpr int cols[]={32,25,8,16,10,10,9,7,5,3,6,2,14,6,6,7,17,11,5,12,7,12,13,5,6,7,8};
    const uint8_t* bytes=reinterpret_cast<const uint8_t*>(w.data());
    size_t offset=640;
    for(int j=0;j<w[8];++j){
        size_t dir=j<16?320+size_t(j)*20:offset;
        size_t start=j<16?offset:offset+20;
        need(dir+20<=n && start<=n,"table directory out of range");
        const int32_t* e=w.data()+dir/4;
        need(e[0]==j && e[1]>=0 && e[1]<=maxTableRows && e[2]==cols[j] && size_t(e[3])==start,"bad table entry");
        const size_t len=size_t(e[1])*cols[j]*4;
        need(len<=n-start && fnv(bytes+start,len)==uint32_t(e[4]),"table bounds or digest mismatch");
        const int32_t* table=w.data()+start/4;
        if(j==0)need(e[1]==1 && table[0]==0 && table[1]==character,"graph character does not match OBS");
        if(j==15)need(e[1]==w[12],"action count mismatch");
        offset=start+len;
    }
    need(offset==n,"extra OBS data");
}

struct Packed{
    explicit Packed(Shape dims)
        : shape(dims),types(dims.rows),dest(dims.rows),raw(dims.rows*D),
          rel(dims.rows*3),edges(dims.edges*3),tok_mask(dims.tokens),act_mask(dims.actions),
          kid_mask(dims.kids),var_mask(dims.vars) {}
    const Shape shape;
    std::vector<int64_t> types,dest;
    std::vector<int16_t> raw;
    std::vector<int64_t> rel,edges;
    std::vector<uint8_t> tok_mask,act_mask,kid_mask,var_mask;
    std::array<int64_t,6> cond{};
    // The pinned Ironclad model uses this input for rule masks. Zero applies
    // no CycleBan or removal rule to the raw policy.
    std::array<int16_t,H> history{};
};
template<typename T>
static void append_hex(std::string& hex,const T* values,size_t count){
    static constexpr char digits[]="0123456789abcdef";
    const auto* bytes=reinterpret_cast<const uint8_t*>(values);
    for(size_t i=0;i<count*sizeof(T);++i){
        hex.push_back(digits[bytes[i]>>4]);
        hex.push_back(digits[bytes[i]&15]);
    }
}

struct EncodingPlan {
    int64_t counts[4]{},rows=0,edges=0;
    Shape shape() const {return {counts[0],counts[3],counts[1],counts[2],rows,edges};}
};

static EncodingPlan plan_frame(const std::vector<int32_t>& words,const TokenLayout& layout){
    EncodingPlan plan;
    int64_t offset=0,length=words.size();
    SpireBuffer args[]={b(words),b(&offset,1),b(&length,1),layout.params,
                        b(plan.counts),b(&plan.rows,1),b(&plan.edges,1)};
    need(spire_v9_encode_plan(args,7)==0,"token plan rejected");
    need(plan.rows>=2 && plan.edges>=0 && plan.counts[3]==words[12],"invalid token plan");
    return plan;
}

static std::string collate(const std::vector<int32_t>& words,Packed& pack,const TokenLayout& layout,
                           const EncodingPlan& plan,bool includeState){
    const auto [T,A,K,V,M,E]=pack.shape;
    const auto n=plan.rows,e=plan.edges;
    const auto& counts=plan.counts;
    int64_t offset=0,length=words.size();
    int64_t r0[]={0,n},e0[]={0,e},act0=0;
    int32_t card_base=0;
    std::vector<int8_t> types(n);
    std::vector<int16_t> raw(n*D),rel(n*3),edges(e*3),cond(6);
    SpireBuffer fill[]={b(words),b(&offset,1),b(&length,1),layout.params,layout.program,layout.counts,layout.lookup,
          b(r0),b(e0),b(types),b(raw),b(rel),b(edges),b(cond),b(&act0,1),b(&card_base,1)};
    need(spire_v9_encode_fill(fill,16)==0,"token fill rejected");
    need(spire_collate_one(counts,types.data(),raw.data(),rel.data(),edges.data(),cond.data(),n,e,D,T,A,K,V,M,E,
        pack.types.data(),pack.raw.data(),pack.rel.data(),pack.dest.data(),pack.edges.data(),pack.tok_mask.data(),pack.act_mask.data(),
        pack.kid_mask.data(),pack.var_mask.data(),pack.cond.data())==0,"collation rejected");
    std::string state;
    if(includeState){
        // Match CycleBan.state_key's unpadded arrays and little-endian counts.
        const std::array<uint32_t,4> nCounts{uint32_t(counts[0]),uint32_t(counts[1]),uint32_t(counts[2]),uint32_t(counts[3])};
        append_hex(state,nCounts.data(),nCounts.size());
        append_hex(state,types.data(),types.size());
        append_hex(state,raw.data(),raw.size());
        append_hex(state,rel.data(),rel.size());
        append_hex(state,edges.data(),edges.size());
        append_hex(state,cond.data(),cond.size());
    }
    return state;
}
struct Engine{
    Ort::Env env{ORT_LOGGING_LEVEL_ERROR,"SpireNative"};
    Ort::AllocatorWithDefaultOptions allocator;
    Ort::SessionOptions options;
    Ort::Session session{nullptr};
    Shape shape;
    int character=5;
    TokenLayout layout=tokenizer_for(5);
    explicit Engine(const std::filesystem::path& graph){
        const auto logicalCores=std::thread::hardware_concurrency();
        int workers=static_cast<int>(std::clamp(logicalCores,1u,4u));
        bool spinDuringInference=false;
#if defined(__APPLE__) && defined(__aarch64__)
        int performanceCores=0;
        size_t valueSize=sizeof(performanceCores);
        if(sysctlbyname("hw.perflevel0.physicalcpu",&performanceCores,&valueSize,nullptr,0)==0 &&
           valueSize==sizeof(performanceCores) && performanceCores>0){
            workers=std::min(performanceCores,8);
            spinDuringInference=workers>1;
        }
#elif defined(_WIN32)
        // Grow the inference pool on larger systems while leaving capacity for the game.
        workers=std::max(workers,static_cast<int>(std::min(logicalCores/2,8u)));
        spinDuringInference=workers>1;
#endif
        options.SetIntraOpNumThreads(workers);
        options.SetInterOpNumThreads(1);
        options.AddConfigEntry(kOrtSessionOptionsConfigAllowIntraOpSpinning,spinDuringInference?"1":"0");
        if(spinDuringInference){
            // Avoid waking a thread for each operator, while letting threads sleep between requests.
            options.AddConfigEntry(kOrtSessionOptionsConfigForceSpinningStop,"1");
        }
        session=Ort::Session(env,graph.c_str(),options);
        const auto metadata=session.GetModelMetadata();
        if(auto id=metadata.LookupCustomMetadataMapAllocated("spire.character_id",allocator)){
            const std::string value(id.get());
            size_t consumed=0;
            character=std::stoi(value,&consumed);
            need(consumed==value.size(),"invalid graph character");
            layout=tokenizer_for(character);
        }
        auto capacity=[](const std::vector<int64_t>& dims,int64_t leading,int64_t trailing){
            if(leading>0){
                need(dims.size()==2&&dims[0]==leading,"unexpected graph input shape");
                return dims[1];
            }
            if(trailing>0){
                need(dims.size()==2&&dims[1]==trailing,"unexpected graph input shape");
                return dims[0];
            }
            need(dims.size()==1,"unexpected graph input shape");
            return dims[0];
        };
        for(size_t i=0;i<session.GetInputCount();++i){
            auto name=session.GetInputNameAllocated(i,allocator);
            const std::string key(name.get());
            auto info=session.GetInputTypeInfo(i);
            auto dims=info.GetTensorTypeAndShapeInfo().GetShape();
            if(key=="tok_mask")shape.tokens=capacity(dims,1,0);
            else if(key=="act_mask")shape.actions=capacity(dims,1,0);
            else if(key=="kid_mask")shape.kids=capacity(dims,0,0);
            else if(key=="var_mask")shape.vars=capacity(dims,0,0);
            else if(key=="types")shape.rows=capacity(dims,0,0);
            else if(key=="edges")shape.edges=capacity(dims,0,3);
        }
        // This checkpoint's exported forward uses the kid/var dimensions
        // internally and prunes the unused mask inputs.
        if(shape.kids==0 || shape.vars==0){
            const bool legacy=shape.tokens==64 && shape.actions==32 && shape.rows==512 && shape.edges==256;
            auto slots=[&](const char* name,int64_t fallback){
                const auto value=metadata.LookupCustomMetadataMapAllocated(name,allocator);
                if(!value)return legacy?fallback:int64_t(0);
                size_t consumed=0;
                const std::string str(value.get());
                const int64_t parsed=std::stoll(str,&consumed);
                need(consumed==str.size(),"invalid graph metadata");
                return parsed;
            };
            if(shape.kids==0)shape.kids=slots("spire.kid_slots",256);
            if(shape.vars==0)shape.vars=slots("spire.var_slots",128);
        }
        const auto [T,A,K,V,M,E]=shape;
        need(T>=2&&T<=maxTokenSlots&&A>=1&&A<=maxTokenSlots&&K>=1&&K<=maxTableRows&&
             V>=1&&V<=maxTableRows&&M>=2&&M<=maxTableRows&&E>=1&&E<=maxTableRows,
             "graph capacities are invalid");
    }
    std::vector<Ort::Value> score(const Packed& p){
        const auto [T,A,K,V,M,E]=shape;
        std::vector<std::string> names; std::vector<Ort::Value> values;
        const auto n=session.GetInputCount();
        names.reserve(n);values.reserve(n);
        for(size_t i=0;i<n;++i){
            auto nm=session.GetInputNameAllocated(i,allocator);
            auto info=session.GetInputTypeInfo(i);
            auto t=info.GetTensorTypeAndShapeInfo();
            auto dims=t.GetShape();
            const std::string key(nm.get());
            const auto dtype=t.GetElementType();
            names.push_back(key);
            const void* src=nullptr;size_t size=0;
            auto set=[&](const auto& x,ONNXTensorElementDataType ty,std::vector<int64_t> expected){
                need(dims==expected&&dtype==ty,"unexpected model contract");src=x.data();size=sizeof(typename std::decay_t<decltype(x)>::value_type)*x.size();};
            if(key=="types")set(p.types,ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64,{M});
            else if(key=="raw")set(p.raw,ONNX_TENSOR_ELEMENT_DATA_TYPE_INT16,{M,D});
            else if(key=="rel")set(p.rel,ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64,{M,3});
            else if(key=="dest")set(p.dest,ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64,{M});
            else if(key=="edges")set(p.edges,ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64,{E,3});
            else if(key=="tok_mask")set(p.tok_mask,ONNX_TENSOR_ELEMENT_DATA_TYPE_BOOL,{1,T});
            else if(key=="act_mask")set(p.act_mask,ONNX_TENSOR_ELEMENT_DATA_TYPE_BOOL,{1,A});
            else if(key=="cond")set(p.cond,ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64,{1,6});
            else if(key=="history")set(p.history,ONNX_TENSOR_ELEMENT_DATA_TYPE_INT16,{1,H});
            else if(key=="kid_mask")set(p.kid_mask,ONNX_TENSOR_ELEMENT_DATA_TYPE_BOOL,{K});
            else if(key=="var_mask")set(p.var_mask,ONNX_TENSOR_ELEMENT_DATA_TYPE_BOOL,{V});
            else throw std::runtime_error("unknown graph input");
            auto v=Ort::Value::CreateTensor(allocator,dims.data(),dims.size(),dtype);
            std::memcpy(v.GetTensorMutableRawData(),src,size);values.push_back(std::move(v));
        }
        std::vector<const char*> ptr;for(const auto& name:names)ptr.push_back(name.c_str());
        const char* outs[]={"logits","value","pwin_logit","floors_pred","hp_pred"};
        return session.Run(Ort::RunOptions{nullptr},ptr.data(),values.data(),values.size(),outs,5);
    }
};
struct Profile {
    explicit Profile(const std::filesystem::path& graph): engine(graph),packed(engine.shape) {}
    Engine engine;
    Packed packed;
};

static std::unique_ptr<Profile> load_compact_profile(const std::filesystem::path& graph,const Engine& full){
    const auto name=graph.filename().u8string();
    const std::string suffix="-fp32.onnx";
    const auto suffixOffset=name.rfind(suffix);
    if(suffixOffset==std::string::npos || suffixOffset+suffix.size()!=name.size())return nullptr;
    const auto compactPath=graph.parent_path()/std::filesystem::u8path(name.substr(0,suffixOffset)+"-small"+suffix);
    if(!std::filesystem::exists(compactPath))return nullptr;
    auto compact=std::make_unique<Profile>(compactPath);
    need(compact->engine.character==full.character && compact->engine.shape.fits(full.shape) &&
         compact->engine.shape.tokens<full.shape.tokens,"incompatible compact graph");
    return compact;
}

static void score_frame(Profile& full,Profile* compact,const std::vector<int32_t>& words,bool stateRequested){
    using Clock=std::chrono::steady_clock;
    using Milliseconds=std::chrono::duration<double,std::milli>;
    const auto received=Clock::now();
    const auto& layout=full.engine.layout;
    validate_obs(words,full.engine.character,layout.tables);
    const auto plan=plan_frame(words,layout);
    const auto shape=plan.shape();
    Profile& profile=compact && shape.fits(compact->engine.shape)?*compact:full;
    auto& engine=profile.engine;
    need(shape.fits(engine.shape),"frame exceeds model input capacity");
    const auto capacity=engine.shape.actions;
    const bool menu=words[16+19]==0 && words[16]!=12;
    const auto state=collate(words,profile.packed,layout,plan,stateRequested && menu);
    const auto encoded=Clock::now();
    auto output=engine.score(profile.packed);
    const auto scored=Clock::now();
    for(size_t i=0;i<output.size();++i){
        const auto info=output[i].GetTensorTypeAndShapeInfo();
        need(info.GetElementType()==ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT &&
             info.GetElementCount()==size_t(i==0?capacity:1),"unexpected graph output");
    }
    const float* logits=output[0].GetTensorData<float>();
    const auto value=output[1].GetTensorData<float>()[0],win=output[2].GetTensorData<float>()[0];
    const auto floors=output[3].GetTensorData<float>()[0],hp=output[4].GetTensorData<float>()[0];
    need(std::isfinite(value)&&std::isfinite(win)&&std::isfinite(floors)&&std::isfinite(hp),"nonfinite value");
    const int n=words[12];
    std::vector<int> rows(n);
    for(int i=0;i<capacity;++i){
        if(i<n){
            need(std::isfinite(logits[i]),"pilot does not handle nonfinite or masked legal rows");
            rows[i]=i;
        }else{
            need(std::isinf(logits[i])&&logits[i]<0,"padding leaked into legal logits");
        }
    }
    std::stable_sort(rows.begin(),rows.end(),[&](int l,int r){return logits[l]>logits[r];});
    const double maxLogit=logits[rows.front()];
    double normalizer=0;
    for(int row:rows)normalizer+=std::exp(logits[row]-maxLogit);
    std::cout<<std::setprecision(10)<<"{\"value\":"<<value
             <<",\"pwin\":"<<1.0/(1.0+std::exp(-double(win)))<<",\"floors_pred\":"<<floors
             <<",\"hp_pred\":"<<hp<<",\"encode_ms\":"<<Milliseconds(encoded-received).count()
             <<",\"infer_ms\":"<<Milliseconds(scored-encoded).count()
             <<",\"token_slots\":"<<engine.shape.tokens<<",\"actions\":[";
    for(size_t i=0;i<rows.size();++i){
        if(i>0)std::cout<<",";
        const auto row=rows[i];
        std::cout<<"{\"row\":"<<row<<",\"logit\":"<<logits[row]
                 <<",\"prob\":"<<std::exp(logits[row]-maxLogit)/normalizer<<"}";
    }
    std::cout<<"]";
    if(!state.empty())std::cout<<",\"state_features\":\""<<state<<"\"";
    std::cout<<"}\n";
}

static void run_worker(const std::filesystem::path& graph){
#ifdef _WIN32
    need(_setmode(_fileno(stdin),_O_BINARY)!=-1,"cannot set binary input mode");
#endif
    std::ios::sync_with_stdio(false);
    std::cin.tie(nullptr);
    Profile full(graph);
    auto compact=load_compact_profile(graph,full.engine);
    std::vector<int32_t> words;
    std::cout<<"{\"ready\":true,\"character_id\":"<<full.engine.character<<"}\n"<<std::flush;
    for(;;){
        uint32_t size=0;
        if(!std::cin.read(reinterpret_cast<char*>(&size),sizeof(size))){
            need(std::cin.eof() && std::cin.gcount()==0,"invalid worker frame header");
            return;
        }
        need(size>=640 && size<=262144 && size%4==0,"invalid worker frame length");
        words.resize(size/4);
        need(bool(std::cin.read(reinterpret_cast<char*>(words.data()),size)),"short worker frame");
        try{
            score_frame(full,compact.get(),words,true);
        }catch(const std::exception& ex){
            std::cerr<<"原生后端拒绝观测："<<ex.what()<<"\n";
            std::cout<<"{\"rejected\":true}\n";
        }
        if(!(std::cout<<std::flush))return;
    }
}

#ifdef _WIN32
int wmain(int argc,wchar_t** argv){
#else
int main(int argc,char** argv){
#endif
    try{
        uint32_t little=1;
        need(*reinterpret_cast<uint8_t*>(&little)==1,"little-endian only");
        if(argc==3 && std::filesystem::path(argv[1])=="--worker"){
            run_worker(argv[2]);
            return 0;
        }
        const bool stateRequested=argc==4 && std::filesystem::path(argv[3])=="--state";
        need(argc==3 || stateRequested,"usage: raw_pilot GRAPH OBS [--state] | raw_pilot --worker GRAPH");
        const auto words=input(argv[2]);
        Profile full(argv[1]);
        score_frame(full,nullptr,words,stateRequested);
        return 0;
    }catch(const std::exception& ex){
        std::cerr<<"error: "<<ex.what()<<"\n";
        return 1;
    }
}

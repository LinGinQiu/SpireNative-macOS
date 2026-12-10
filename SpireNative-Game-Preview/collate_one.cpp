// Checked single-session token collation for the Ironclad offline pilot.
// Integers and masks only; history is generated separately by the caller.
#include <cstdint>
#include <stddef.h>
extern "C" int spire_collate_one(
 const int64_t* counts,const int8_t* types,const int16_t* raw,const int16_t* rel,const int16_t* edges,const int16_t* cond,
 int64_t rows,int64_t actual_edges,int64_t width,int64_t T,int64_t A,int64_t K,int64_t V,int64_t M,int64_t E,
 int64_t* otypes,int16_t* oraw,int64_t* orel,int64_t* dest,int64_t* oedges,
 uint8_t* tok_mask,uint8_t* act_mask,uint8_t* kid_mask,uint8_t* var_mask,int64_t* ocond
){
 if(rows<2||rows>16384||actual_edges<0||actual_edges>16384||width!=32||
    T<2||T>2048||A<1||A>2048||K<0||K>16384||V<0||V>16384||
    M<rows||M>16384||E<actual_edges||E>16384)return -1;
 const int64_t t=counts[0],k=counts[1],v=counts[2],a=counts[3];
 if(t<2||t>T||k<0||k>K||v<0||v>V||a<1||a>A||t+k+v+a!=rows)return -2;
 const int64_t N=T+K+V+A;
 for(int64_t i=0;i<M;i++){
  const bool live=i<rows;
  otypes[i]=live?types[i]:0;
  for(int64_t j=0;j<width;j++)oraw[i*width+j]=live?raw[i*width+j]:0;
  if(!live)dest[i]=N+1;
  else if(i<t)dest[i]=i;
  else if(i<t+k)dest[i]=T+i-t;
  else if(i<t+k+v)dest[i]=T+K+i-t-k;
  else dest[i]=T+K+V+i-t-k-v;
 }
 for(int64_t i=0;i<M;i++)for(int64_t j=0;j<3;j++){
  const int64_t r=i<rows?rel[i*3+j]:-1;
  if(r>=rows)return -3;
  orel[i*3+j]=r<0?N:dest[r];
 }
 for(int64_t i=0;i<E;i++){
  if(i>=actual_edges){oedges[i*3]=oedges[i*3+1]=N;oedges[i*3+2]=0;continue;}
  const auto src=edges[i*3],dst=edges[i*3+1],dir=edges[i*3+2];
  if(src<0||src>=rows||dst<0||dst>=rows||(dir!=0&&dir!=1))return -4;
  oedges[i*3]=dest[src];oedges[i*3+1]=dest[dst];oedges[i*3+2]=dir;
 }
 for(int64_t i=0;i<6;i++)ocond[i]=cond[i];
 for(int64_t i=0;i<T;i++)tok_mask[i]=i<t;
 for(int64_t i=0;i<A;i++)act_mask[i]=i<a;
 for(int64_t i=0;i<K;i++)kid_mask[i]=i<k;
 for(int64_t i=0;i<V;i++)var_mask[i]=i<v;
 return 0;
}

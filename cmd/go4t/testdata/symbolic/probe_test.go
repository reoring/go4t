package symbolic

// Run against Go emitted from the unmodified v0.12 generation model. Code
// in this private module is deliberately independent of the symbolic search.
const generationProbe = `package main
import (
 "encoding/json"
 "math"
 "os"
 m "go4trun/model"
)
func main() {
 var req struct{Faulty bool; Word []string}
 if err:=json.NewDecoder(os.Stdin).Decode(&req);err!=nil {panic(err)}
 var result struct{Sampled, Hand [5][4]uint8; Checked,FirstFailure int; Sent bool}
 blocks:=[...]m.Block{m.BlockClear,m.BlockFresh,m.BlockStale,m.BlockDelivered,m.BlockBad}
 events:=[...]m.Event{m.EventIssue,m.EventRevoke,m.EventAdvance,m.EventDeliver}
 classify:=func(s m.State)int{
  q:=m.Project(s,true)
  if m.Safe(s)!=m.SafeBlock(q){panic("bad safety reflection")}
  for i,b:=range blocks {if b==q{return i}}
  panic("outside refined blocks")
 }
 for i,a:=range blocks {for e,event:=range events {for j,b:=range blocks {
  if m.May(a,event,b,true,req.Faulty){result.Hand[i][e]|=1<<j}
 }}}
 values:=[]int64{math.MinInt64,-1,0,1,2,math.MaxInt64}
 for _,current:=range values {for _,request:=range values {for mask:=0;mask<8;mask++ {
  s:=m.State{Current:current,Request:request,Pending:mask&1!=0,Revoked:mask&2!=0,Sent:mask&4!=0}
  i:=classify(s)
  for e,event:=range events {
   j:=classify(m.Step(s,event,req.Faulty))
   result.Sampled[i][e]|=1<<j
   result.Checked++
  }
 }}}
 s:=m.Initial(0)
 if classify(s)!=0 {panic("start mismatch")}
 result.FirstFailure=-1
 for i,name:=range req.Word {
  var event m.Event
  switch name {
  case "Issue":event=m.EventIssue
  case "Revoke":event=m.EventRevoke
  case "Advance":event=m.EventAdvance
  case "Deliver":event=m.EventDeliver
  default:panic("unknown event")
  }
  s=m.Step(s,event,req.Faulty)
  if !m.Safe(s) {result.FirstFailure=i+1;break}
 }
 result.Sent=s.Sent
 if err:=json.NewEncoder(os.Stdout).Encode(result);err!=nil{panic(err)}
}`

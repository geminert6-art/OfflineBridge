package org.offlinebridge.app;
import java.io.IOException;
import java.time.Instant;
import java.util.*;

public final class LinkedReviewTest {
    static int checks;static final String O="1234567890abcdef",P="abcdef0123456789",I="fedcba9876543210",PEER=String.join("",Collections.nCopies(64,"a"));
    static final Instant NOW=Instant.parse("2026-01-01T00:00:00Z"),END=NOW.plusSeconds(600);
    interface Trial{void run()throws Exception;}
    static void yes(boolean b,String n){checks++;if(!b)throw new AssertionError(n);}
    static void no(Trial t,String n)throws Exception{try{t.run();throw new AssertionError(n);}catch(IOException expected){checks++;}}
    static OfferReview.Entry f(String p,int h){return new OfferReview.Entry(p,1,String.format(Locale.ROOT,"%064x",h));}
    static LinkedReview.Row row(String a,String t,String k,OfferReview.Entry old,OfferReview.Entry primary,String... options){return new LinkedReview.Row(a,a,a,t,k,"Reviewed by engine","",f(t,1),old,primary,Arrays.asList(options),false);}
    static OfferReview.Snapshot receipt(List<LinkedReview.Row> rs,int h)throws Exception{List<OfferReview.Entry> fs=new ArrayList<>();for(LinkedReview.Row r:rs)fs.add(f(r.original,h));return OfferReview.completedReceipt(O,PEER,"Shelf",P,"completed",false,fs.size(),fs.size(),fs);}
    static LinkedReview.Plan plan(List<LinkedReview.Row> rows)throws Exception{return LinkedReview.checked(I,P,O,END,NOW,receipt(rows,1),rows);}
    static void rejectRow(LinkedReview.Row r,String reason)throws Exception{no(()->plan(Collections.singletonList(r)),reason);}
    public static void main(String[] args)throws Exception{
        String a=" notes",b="gone",alt=" notes (peer)",pick=LinkedReview.USE_PEER,back=LinkedReview.RESTORE_PEER,both=LinkedReview.KEEP_BOTH,keep=LinkedReview.KEEP_DELETION;
        List<LinkedReview.Row> rows=new ArrayList<>();rows.add(row(a,alt,"conflict",null,f(a,2),both,pick));rows.add(row(b,b,"keep-deletion",null,null,keep,back));rows.add(row("added","added","add",null,null));rows.add(row("shared","shared","replace",f("shared",2),null));rows.add(row("newer","newer","keep-local",f("newer",2),null));rows.add(row("same","same","skip",f("same",1),null));rows.add(row("edited","edited (separate)","skip",f("edited (separate)",1),null,both,back));rows.add(new LinkedReview.Row("done","done","done","done","already-applied","Already applied",pick,f("done",1),f("done",2),null,Collections.emptyList(),true));
        for(int i=rows.size();i<512;i++){String name="dir/page-file "+i;rows.add(row(name,name,"add",null,null));}
        LinkedReview.Plan p=plan(rows);yes(p.pages()==43&&p.page(42).size()==8,"complete 512 files/43 pages");yes(p.current(NOW)&&!p.current(END),"expiry is strict");yes(p.row(a)!=null&&p.row(a.trim())==null,"exact whitespace key");
        LinkedReview.Session s=new LinkedReview.Session(p);yes(!s.canOpen(1)&&!s.markVisible(42),"cannot skip pages");yes(s.choose(0,a,pick)&&s.choose(0,b,back)&&s.primaryChanges()==2,"two primary choices");yes(!s.choose(0,a.trim(),pick)&&!s.choose(1,a,pick)&&!s.choose(0,a,"invented"),"unknown path/page/choice refused");yes(s.choose(0,a,both)&&s.primaryChanges()==1&&s.choose(0,a,pick),"default resets decision");yes(!s.approve(42,true,true,NOW),"no partial approval");
        for(int i=0;i<s.pages();i++)yes(s.markVisible(i),"view each page "+i);
        yes(!s.approve(42,false,true,NOW)&&!s.approve(42,true,false,NOW)&&!s.approve(42,true,true,END),"both acknowledgements and time required");yes(s.approve(42,true,true,NOW)&&!s.choose(0,a,both),"sealed session");Map<String,String> decisions=s.authorize(p.receipt,true,NOW);yes(decisions.size()==2&&pick.equals(decisions.get(a))&&back.equals(decisions.get(b)),"only exact selected enums serialized");no(()->s.authorize(p.receipt,true,NOW),"no replay");
        LinkedReview.Plan easy=plan(Collections.singletonList(rows.get(0)));LinkedReview.Session def=new LinkedReview.Session(easy);yes(def.markVisible(0)&&def.approve(0,true,false,NOW)&&def.authorize(easy.receipt,true,NOW).isEmpty(),"keep-both default needs no primary consent and sends no choice");
        for(int mode=0;mode<4;mode++){LinkedReview.Session bad=new LinkedReview.Session(easy);bad.markVisible(0);bad.approve(0,true,false,NOW);final int m=mode;if(m==3)bad.cancel();no(()->bad.authorize(m==0?receipt(easy.rows,99):easy.receipt,m!=1,m==2?END:NOW),"changed bytes, revoked link, expired plan, cancelled session "+m);no(()->bad.authorize(easy.receipt,true,NOW),"failure cannot be replayed "+m);}
        rejectRow(row(a,alt,"conflict",null,f(a,2),pick,both),"wrong default");rejectRow(row(a,a,"conflict",null,f(a,2),both,pick),"same-name default conflict");rejectRow(row(a,alt,"conflict",null,null,both,pick),"replace without original");rejectRow(row(a,alt,"conflict",null,f(a,2),both,back),"restore when not absent");rejectRow(row(a,a,"add",f(a,2),null),"add over existing");rejectRow(row(a,a,"replace",null,null),"replacement missing expected");rejectRow(row(a,a,"skip",f(a,2),null),"skip unlike bytes");rejectRow(row(a,a,"delete",null,null),"unknown action");rejectRow(row(a,"../escape","add",null,null),"unsafe target");rejectRow(row(a,alt,"conflict",null,f("different",2),both,pick),"primary fingerprint wrong path");
        no(()->LinkedReview.checked(I,P,O,END,NOW,receipt(easy.rows,5),easy.rows),"unmatched staged bytes");no(()->LinkedReview.checked(I,P,"different-offer-id",END,NOW,easy.receipt,easy.rows),"wrong reviewed transfer");no(()->LinkedReview.checked(I,P,O,NOW,NOW,easy.receipt,easy.rows),"stale preview at load");no(()->LinkedReview.checked(I,P,O,END,NOW,p.receipt,rows.subList(0,511)),"omitted last file");
        LinkedReview.Row s1=row(a,alt,"skip",f(alt,1),f(a,2),both,pick),s2=row(alt,alt,"skip",f(alt,1),null);
        LinkedReview.Plan overlap=plan(Arrays.asList(s1,s2));LinkedReview.Session os=new LinkedReview.Session(overlap);
        yes(overlap.rows.size()==2&&os.markVisible(0)&&os.approve(0,true,false,NOW)&&os.authorize(overlap.receipt,true,NOW).isEmpty(),"one existing alternate can satisfy two verified nonmutating skips");
        os=new LinkedReview.Session(overlap);yes(os.choose(0,a,pick)&&os.markVisible(0)&&os.approve(0,true,true,NOW)&&pick.equals(os.authorize(overlap.receipt,true,NOW).get(a)),"explicit primary distinct from shared alternate can be selected");
        no(()->plan(Arrays.asList(row(a,alt,"conflict",null,f(a,2),both,pick),s2)),"a mutating target followed by a skip cannot overlap");
        no(()->plan(Arrays.asList(s2,row(a,alt,"conflict",null,f(a,2),both,pick))),"skip followed by a mutating target cannot overlap");
        LinkedReview.Row different=new LinkedReview.Row(alt,alt,alt,alt,"skip","Already here","",f(alt,3),f(alt,3),null,Collections.emptyList(),false);
        OfferReview.Snapshot twoHashes=OfferReview.completedReceipt(O,PEER,"Shelf",P,"completed",false,2,2,Arrays.asList(f(a,1),f(alt,3)));
        no(()->LinkedReview.checked(I,P,O,END,NOW,twoHashes,Arrays.asList(s1,different)),"two valid but different hashes cannot share one skip target");
        LinkedReview.Row sameStage=new LinkedReview.Row(alt,alt,a,alt,"skip","Already here","",f(alt,1),f(alt,1),null,Collections.emptyList(),false);
        no(()->plan(Arrays.asList(s1,sameStage)),"even identical nonmutating rows require distinct published staging paths");
        String other="another";LinkedReview.Row usesPrimary=new LinkedReview.Row(other,other,other,a,"skip","Existing alternate","",f(a,2),f(a,2),f(other,5),Arrays.asList(both,pick),false);
        OfferReview.Snapshot crossing=OfferReview.completedReceipt(O,PEER,"Shelf",P,"completed",false,2,2,Arrays.asList(f(a,1),f(other,2)));
        LinkedReview.Plan cross=LinkedReview.checked(I,P,O,END,NOW,crossing,Arrays.asList(s1,usesPrimary));LinkedReview.Session cs=new LinkedReview.Session(cross);
        yes(!cross.choiceFits(s1,pick)&&!cs.choose(0,a,pick)&&cs.primaryChanges()==0,"nondefault write cannot change a different row's reviewed destination");
        yes(cs.choose(0,a,both)&&cs.choose(0,other,pick),"nonoverlapping original and safe defaults remain available");
        System.out.println("Linked review consent: "+checks+" checks passed");
    }
}

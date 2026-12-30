package org.offlinebridge.app;
import java.net.*;
public final class LocalActionDeadlineTest {
    static int checks;
    static void yes(boolean b){checks++;if(!b)throw new AssertionError("deadline check "+checks);}
    static class Fake extends URLConnection {
        Fake()throws Exception{super(new URL("http://127.0.0.1:1/"));}
        public void connect(){throw new AssertionError("test must not connect");}
    }
    public static void main(String[] args)throws Exception{
        Fake c=new Fake();c.setConnectTimeout(7000);
        for(String a:new String[]{null,"","state","transferDetails","unknown","send","accept"}){
            LocalActionDeadline.configure(c,a);yes(c.getReadTimeout()==45000&&c.getConnectTimeout()==7000);
        }
        for(String a:new String[]{"previewSync","reviewIncoming","applySync"}){
            LocalActionDeadline.configure(c,a);yes(c.getReadTimeout()==330000&&c.getConnectTimeout()==7000);
        }
        for(String a:new String[]{"commitIncoming","restoreVersion"}){
            LocalActionDeadline.configure(c,a);yes(c.getReadTimeout()==630000&&c.getConnectTimeout()==7000);
        }
        for(String a:new String[]{"applySync","commitIncoming","restoreVersion","send","accept"})
            yes(LocalActionDeadline.uncertainMutation(a)&&LocalActionDeadline.timeoutMessage(a).contains("before retrying"));
        for(String a:new String[]{null,"previewSync","reviewIncoming","unknown"})
            yes(!LocalActionDeadline.uncertainMutation(a)&&LocalActionDeadline.timeoutMessage(a).contains("fresh review"));
        System.out.println("Local action deadline: "+checks+" checks passed");
    }
}

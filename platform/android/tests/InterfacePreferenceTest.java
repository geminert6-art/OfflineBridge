package org.offlinebridge.app;

public final class InterfacePreferenceTest {
    private static int checks;
    private static void check(boolean ok,String label){checks++;if(!ok)throw new AssertionError(label);}
    public static void main(String[] args){
        InterfacePreference.State fresh=InterfacePreference.from(null,false);check(!fresh.coldFull()&&fresh.preferred.equals("native"),"fresh install defaults native");check(!InterfacePreference.from("invalid",false).coldFull(),"invalid preference fails native");
        InterfacePreference.State trying=InterfacePreference.fullAttempt(fresh);check(!trying.coldFull()&&trying.fullFailed&&trying.preferred.equals("native"),"unfinished explicit full attempt remains native on next cold start");
        InterfacePreference.State once=InterfacePreference.fullReady(trying,false);check(!once.coldFull()&&!once.fullFailed&&once.preferred.equals("native"),"successful temporary full does not remember choice");
        InterfacePreference.State remember=InterfacePreference.fullReady(trying,true);check(remember.coldFull()&&remember.preferred.equals("full")&&!remember.fullFailed,"explicit remember only after verified ready");
        InterfacePreference.State crash=InterfacePreference.fullAttempt(remember);check(!crash.coldFull()&&crash.preferred.equals("full")&&crash.fullFailed,"persisted full failing is unhealthy and cold native without changing choice");
        check(!InterfacePreference.fullAttempt(crash).coldFull(),"repeat failed renderer never automatically cold full");
        InterfacePreference.State tempNative=InterfacePreference.chooseNative(remember,false);check(tempNative.coldFull(),"temporary share/native review leaves remembered full unchanged");
        InterfacePreference.State chosenNative=InterfacePreference.chooseNative(remember,true);check(!chosenNative.coldFull()&&chosenNative.preferred.equals("native"),"explicit native preference replaces full");
        check(InterfacePreference.fullReady(crash,true).coldFull(),"explicit successful retry clears unhealthy flag");
        System.out.println("Android startup preference state checks passed: "+checks);
    }
}

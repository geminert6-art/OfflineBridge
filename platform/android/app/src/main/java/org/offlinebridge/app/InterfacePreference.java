package org.offlinebridge.app;

/** Pure startup-mode decision policy. A mode choice is distinct from a renderer
 * health flag. Failed or unfinished full-screen attempts default to native on
 * later cold starts, without silently changing the user's explicit preference. */
final class InterfacePreference {
    static final String NATIVE="native",FULL="full";
    static final class State {
        final String preferred;final boolean fullFailed;
        State(String preferred,boolean fullFailed){this.preferred=FULL.equals(preferred)?FULL:NATIVE;this.fullFailed=fullFailed;}
        boolean coldFull(){return FULL.equals(preferred)&&!fullFailed;}
    }
    static State from(String stored,boolean failed){return new State(stored,failed);}
    static State fullAttempt(State stored){return new State(stored.preferred,true);}
    static State fullReady(State stored,boolean explicitRemember){return new State(explicitRemember?FULL:stored.preferred,false);}
    static State chooseNative(State stored,boolean explicitRemember){return new State(explicitRemember?NATIVE:stored.preferred,stored.fullFailed);}
}

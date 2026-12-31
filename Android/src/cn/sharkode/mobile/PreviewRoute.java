package cn.sharkode.mobile;

import java.util.Objects;

/** Owned by the main looper. Ignore late losses for the previous default network. */
final class PreviewRoute<T> {
    private T current;
    private String signature;
    // Same default Network can gain IPv6 or change IPv4 without onAvailable.
    boolean addresses(T network,String next){
        if(!Objects.equals(network,current)||current==null)return false;
        String previous=signature;
        signature=next;
        if(settling||previous==null||previous.equals(next))return false;
        settling=true;
        return true;
    }
    private boolean observed,settling;
    void initialize(T network){current=network;observed=true;}
    boolean available(T network){
        if(Objects.equals(network,current))return false;
        signature=null;current=network;settling=true;return true;
    }
    boolean lost(T network){
        if(!Objects.equals(network,current))return false;
        current=null;settling=false;return true;
    }
    boolean offline(){return observed&&current==null;}
    boolean ready(){return !offline()&&!settling;}
    boolean settle(){
        if(!settling||current==null)return false;
        settling=false;return true;
    }
}

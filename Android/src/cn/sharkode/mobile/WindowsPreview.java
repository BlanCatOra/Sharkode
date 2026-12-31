package cn.sharkode.mobile;

/** Windows supports pushed video on the peer, but request/reply uses screen or window. */
final class WindowsPreview {
    private boolean windows,peer,stillOnly;
    void observe(String platform,boolean supportsPeer){
        if(platform.isEmpty())return;
        windows="windows".equals(platform);
        peer=supportsPeer;
    }
    boolean windows(){return windows;}
    boolean canConnect(){return windows&&peer;}
    boolean usePush(boolean advertised){return advertised&&!stillOnly;}
    private boolean captureFallback;
    boolean captureFallback(){return captureFallback;}
    boolean needsSnapshot(){return windows||stillOnly;}
    void receivedFrame(){captureFallback=false;}
    boolean retryStill(boolean wasPushing, boolean capture){
        if((!canConnect()&&!capture)||!wasPushing||stillOnly)return false;
        captureFallback=capture;
        stillOnly=true;
        return true;
    }
    static boolean mainDisplay(String target){
        return "desktop".equals(target)||"$main-display".equals(target);
    }
    boolean missingTarget(String target,String reason){
        if(!windows||mainDisplay(target)||reason==null)return false;
        return reason.contains("目标窗口已关闭或最小化")||reason.contains("显示器已断开")||
               reason.equals("无效窗口")||reason.equals("窗口标识无效。");
    }
}

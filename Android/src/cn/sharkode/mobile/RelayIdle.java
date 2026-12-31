package cn.sharkode.mobile;

/** Only completed relay reads count. Keep no image data after the preview closes. */
final class RelayIdle {
    private long lastAction, delivered=-1, reported=-1;
    private String previous="",digest="";
    synchronized void hint(org.json.JSONObject request)throws Exception{
        if(!digest.isEmpty())request.put("stillDigest",digest);
    }
    synchronized void restore(org.json.JSONObject frame)throws Exception{
        if(!previous.isEmpty()&&frame.has("jpeg")&&frame.optString("jpeg").isEmpty()&&!frame.has("avcPayload"))frame.put("jpeg",previous);
    }
    private void clear(){previous="";digest="";}

    private boolean sampled;
    RelayIdle(long now){lastAction=now;}
    synchronized boolean touch(long now){
        lastAction=now;
        if(delivered<0 || now-delivered>=16000 || (reported>=0 && now-reported<5000))return false;
        reported=now;
        return true;
    }
    synchronized boolean slow(long now){return now-lastAction>=120000;}
    synchronized void direct(){delivered=-1;sampled=false;clear();}
    synchronized int receive(long now,String jpeg)throws Exception{
        delivered=now;
        if(!slow(now)){sampled=false;clear();return 0;}
        if(now-lastAction>=900000)return -1;
        boolean still=sampled && !jpeg.isEmpty() && previous.equals(jpeg);
        sampled=!jpeg.isEmpty();
        if(!still){
            clear();
            if(sampled){
                previous=jpeg;
                byte[] bytes=android.util.Base64.decode(jpeg,0);
                digest=android.util.Base64.encodeToString(java.security.MessageDigest.getInstance("SHA-256").digest(bytes),2);
            }
        }
        return now-lastAction>=300000 && still?4000:2000;
    }
}

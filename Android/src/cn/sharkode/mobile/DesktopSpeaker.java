package cn.sharkode.mobile;

import android.media.*;
import android.os.SystemClock;
import java.security.SecureRandom;

/** Listen only on the selected authenticated preview. No background playback or auto-reconnect. */
final class DesktopSpeaker {
    private final Main app;
    private volatile long ticket;
    private boolean ready;
    DesktopSpeaker(Main app){this.app=app;}
    boolean enabled(){return ticket!=0;}
    boolean ready(){return ready;}
    private void changed(){
        if(app.stage!=null)app.stage.glyphs();
        app.fullscreen.speakerChanged();
    }
    void stop(){
        if(!enabled())return;
        ticket=0;ready=false;changed();
    }
    void toggle(){
        if(enabled()){stop();return;}
        if(app.voiceDock.recording()||app.sky.active||app.paused)return;
        HostClient host=app.host;
        peer.Link channel=app.direct.output(host);
        if(channel==null){app.temporaryNote("电脑声音需要直连，请检查连接方式");return;}
        if(!app.direct.supportsOutput(channel)){app.temporaryNote("请更新电脑端以收听电脑声音");return;}
        long id=(new SecureRandom().nextLong()&Long.MAX_VALUE)|1;
        ticket=id;changed();
        new Thread(()->listen(host,channel,id),"sharkode-output").start();
    }
    private void listen(HostClient host,peer.Link channel,long id){
        String error="电脑声音连接中断，请重试";
        AudioTrack track=null;
        try{
            channel.openSpeaker();
            long renewed=0,last=SystemClock.elapsedRealtime();
            boolean confirmed=false;
            while(ticket==id&&app.direct.output(host)==channel){
                long now=SystemClock.elapsedRealtime();
                if(now-renewed>=650&&channel.requestSpeaker(id,true))renewed=now;
                byte[] pcm=channel.readSpeaker(id,120);
                if(ticket!=id||app.direct.output(host)!=channel)return;
                if(pcm.length==1&&pcm[0]==2){error="电脑声音采集失败，请检查电脑的音频输出和录屏权限";return;}
                if(pcm.length>1||pcm[0]==1){
                    last=SystemClock.elapsedRealtime();
                    if(!confirmed){
                        confirmed=true;
                        app.main.post(()->{if(ticket==id){ready=true;changed();}});
                    }
                }else if(now-last>5000){error="电脑声音连接超时，请重试";return;}
                if(pcm.length<=1)continue;
                if(track==null){
                    int mono=AudioFormat.CHANNEL_OUT_MONO,format=AudioFormat.ENCODING_PCM_16BIT;
                    int size=AudioTrack.getMinBufferSize(24000,mono,format);
                    if(size<=0)return;
                    track=new AudioTrack.Builder()
                        .setAudioAttributes(new AudioAttributes.Builder().setUsage(AudioAttributes.USAGE_MEDIA).setContentType(AudioAttributes.CONTENT_TYPE_MUSIC).build())
                        .setAudioFormat(new AudioFormat.Builder().setSampleRate(24000).setChannelMask(mono).setEncoding(format).build())
                        .setBufferSizeInBytes(Math.max(size,2880)).setTransferMode(AudioTrack.MODE_STREAM).build();
                    track.play();
                }
                if(track.write(pcm,0,pcm.length,AudioTrack.WRITE_BLOCKING)<0)return;
            }
        }catch(Exception ignored){}
        finally{
            channel.requestSpeaker(id,false);
            if(track!=null){try{track.pause();track.flush();}catch(IllegalStateException ignored){}track.release();}
            String message=error;
            app.main.post(()->{if(ticket==id){stop();app.temporaryNote(message);}});
        }
    }
}

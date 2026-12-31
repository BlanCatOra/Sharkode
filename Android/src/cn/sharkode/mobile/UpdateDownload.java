package cn.sharkode.mobile;

import java.io.FilterInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.util.Locale;

// Count bytes on the wire, not bytes reconstructed from the installed APK.
final class UpdateDownload extends FilterInputStream {
    interface Report { void show(String label,int percent); }
    private final Report report;
    private final String stage;
    private final long total;
    private long received,lastReport;

    UpdateDownload(InputStream input,long length,String stage,Report report)throws IOException{
        super(input);
        if(length>ApkDelta.LIMIT||length==0)throw new IOException("invalid update length");
        this.total=length;
        this.stage=stage;
        this.report=report;
        publish();
    }
    private static String size(long bytes){
        if(bytes<1024)return bytes+" B";
        return String.format(Locale.ROOT,bytes<1048576?"%.1f KB":"%.2f MB",
            bytes/(bytes<1048576?1024.0:1048576.0));
    }
    private void publish(){
        lastReport=System.nanoTime();
        if(total<0)report.show(stage+"\n已下载 "+size(received),-1);
        else{
            int percent=(int)(received*100/total);
            report.show(stage+" · "+percent+"%\n"+size(received)+" / "+size(total),percent);
        }
    }
    private void count(int n)throws IOException{
        if(Thread.currentThread().isInterrupted())throw new IOException("interrupted");
        if(n<0){
            if(received==0||(total>0&&received!=total))throw new IOException("incomplete download");
            if(total<0)publish();
            return;
        }
        if(n==0)return;
        received+=n;
        if(received>ApkDelta.LIMIT||(total>0&&received>total))throw new IOException("oversized download");
        if(received==n||received==total||System.nanoTime()-lastReport>=200_000_000L)publish();
    }
    @Override public int read()throws IOException{
        int value=in.read();
        count(value<0?-1:1);
        return value;
    }
    @Override public int read(byte[] b,int off,int len)throws IOException{
        int n=in.read(b,off,len);
        count(n);
        return n;
    }
}

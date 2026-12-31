package cn.sharkode.mobile;

/** Decide once per finger pair. Zoom is local, wheel events go to the host. */
final class FullscreenGesture {
    enum Mode { WAIT, ZOOM, WHEEL }
    private Mode mode;
    private float span, x, y;
    float fromX, fromY, toX, toY, ratio;

    void begin(float ax,float ay,float bx,float by){
        x=(ax+bx)/2; y=(ay+by)/2;
        span=(float)Math.hypot(ax-bx,ay-by);
        mode=Mode.WAIT;
    }

    Mode move(float ax,float ay,float bx,float by,int slop){
        float next=(float)Math.hypot(ax-bx,ay-by);
        toX=(ax+bx)/2; toY=(ay+by)/2;
        if(mode==Mode.WAIT){
            float spread=Math.abs(next-span);
            double travel=Math.hypot(toX-x,toY-y);
            if(spread>slop && spread>travel)mode=Mode.ZOOM;
            else if(travel>slop)mode=Mode.WHEEL;
            else return mode;
        }
        fromX=x; fromY=y;
        ratio=Math.max(slop,next)/Math.max(1,Math.max(slop,span));
        x=toX; y=toY; span=next;
        return mode;
    }
    boolean zooming(){return mode==Mode.ZOOM;}
}

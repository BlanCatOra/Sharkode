package cn.sharkode.mobile;

import android.content.Context;
import android.os.SystemClock;
import org.json.JSONObject;
import java.io.*;
import java.util.UUID;
import peer.Peer;
import peer.AndroidInput;
import static java.nio.charset.StandardCharsets.UTF_8;
import java.util.concurrent.*;

// The video worker owns this link. A failed negotiation leaves cloud preview usable.
final class DirectPreview {
    private final StreamMeter meter;
    DirectPreview(StreamMeter meter){this.meter=meter;}
    private peer.Link channel;
    private boolean rpcRegistered;
    private LiveFrames inbox;
    private static final class InputRoute{
        final HostClient host; final AndroidInput input;
        InputRoute(HostClient host,peer.Link channel){this.host=host;input=channel.androidInput();}
    }
    private volatile InputRoute inputRoute;
    private volatile HostClient trickleHost;
    private volatile boolean canHandover;
    boolean canHandover(HostClient host){
        Link link=active;
        return canHandover&&link!=null&&link.host==host&&trickleHost==host&&link.device.equals(host.deviceId());
    }
    void recheckNetwork(HostClient host){
        Link link=active;
        if(link!=null&&link.host==host&&link.device.equals(host.deviceId())&&canHandover(host))link.peer.networkChanged();
    }
    // On the video worker after the network has settled. Leave both media
    // and the ordered input lane on the old peer while a replacement gathers.
    void pathChanged(Main ctx,HostClient host,long changedAt){
        if(!canHandover(host)||negotiating!=null||channel==null)return;
        // The native age is sampled during the JNI call. Taking "now" on
        // return could count time descheduled in JNI as proof of fresh media.
        // Both clocks truncate to milliseconds, so leave a rounding margin.
        long elapsed=SystemClock.elapsedRealtime()-changedAt;
        long age=channel.lastPacketAge();
        if(age>=0&&age+1<elapsed)return;
        negotiate(ctx,host,true,null);
    }
    void observeCapabilities(HostClient host,JSONObject state){
        trickleHost=state.optBoolean("trickleV1")?host:null;
    }
    private static final ExecutorService signalling=Executors.newCachedThreadPool();
    // CompletableFuture.cancel does not wake gomobile. Publish only the
    // pending peer here, never the viewer that is still displaying frames.
    private static final class Pending {
        final CompletableFuture<Void> interruptRelay=new CompletableFuture<>();
        volatile boolean cancelled;
        volatile peer.Link viewer;
        private boolean handedOff;
        private CompletableFuture<peer.Link> preparation;
        synchronized void discardPreparation(){
            if(!handedOff)cancel();
        }
        synchronized boolean claim(){
            if(cancelled||handedOff)return false;
            handedOff=true;
            return true;
        }
        void gather(String preference){
            preparation=CompletableFuture.supplyAsync(()->{
                try{
                    peer.Link local=create(preference,false);
                    local.prepareOffer();
                    check();
                    return local;
                }catch(Exception failed){
                    peer.Link local=viewer;
                    if(local!=null)local.close();
                    return null;
                }
            },signalling);
        }
        private peer.Link create(String preference,boolean retry)throws Exception{
            check();
            String stun="stun:gateway.example.invalid:443";
            peer.Link peer=Peer.newViewerLink(stun,"",preference,retry);
            viewer=peer;
            try{
                check();
                peer.enableVideoReceiver();
                return peer;
            }catch(Exception failed){peer.close();throw failed;}
        }
        peer.Link takeOrCreate(String preference,boolean retry,OpeningTrace trace)throws Exception{
            peer.Link local=preparation==null?null:preparation.get();
            check();
            if(local==null)return create(preference,retry);
            if(trace!=null)trace.prepared();
            return local;
        }
        void cancel(){
            cancelled=true;
            peer.Link p=viewer;
            if(p!=null)signalling.execute(p::close);
        }
        void check(){
            if(cancelled)throw new CancellationException();
        }
    }
    private static final class Link {
        final long negotiationStarted=SystemClock.elapsedRealtime();
        final long offerAt;
        final HostClient host;
        final peer.Link peer;
        final String id=UUID.randomUUID().toString();
        final boolean independent,push,switchable,compact,rpc,backgroundHold;
        final String platform;
        boolean mic;
        private CompletableFuture<Void> report;
        private boolean reported;
        private void result(String phase){
            if(reported)return;
            reported=true;
            report.thenRunAsync(()->sendMetric(phase),signalling);
        }
        private String device;
        private String reason="";
        private void sendMetric(String phase){
            if(device.isEmpty()||!device.equals(host.deviceId())||host.voiceToken().isEmpty())return;
            try{host.post("routes/"+device+"/"+id+"/"+phase,"ice".equals(phase)?Main.obj("reason",reason):new JSONObject());}catch(Exception ignored){}
        }
        private volatile boolean checking;
        Link(Context ctx,HostClient host,boolean retry,String preference,boolean trickle,OpeningTrace trace,Pending pending)throws Exception{
            pending.check();
            this.host=host;
            device=host.deviceId();
            report=CompletableFuture.runAsync(()->sendMetric("attempt"),signalling);
            android.net.ConnectivityManager network=ctx.getSystemService(android.net.ConnectivityManager.class);
            compact=network!=null&&network.isActiveNetworkMetered();
            try{peer=pending.takeOrCreate(preference,retry,trace);}
            catch(Exception failed){
                if(!pending.cancelled)result("gather");
                throw failed;
            }
            ConnectionCard card=trace==null?null:trace.card;
            int sampleId=card==null?0:card.begin();
            String phase="gather";
            try{
                pending.check();
                if(trickle)peer.enableTrickle();
                String offer=peer.offer();
                pending.check();
                if(!device.equals(host.deviceId()))throw new IOException("连接设备已变化");
                phase="signal";
                offerAt=SystemClock.elapsedRealtime();
                JSONObject state=host.handle("remote",Main.obj("peerOffer",Main.obj("_0",id,"_1",offer)));
                pending.check();
                if(trace!=null){trace.observe(state);trace.mark("signal");}
                platform=state.optString("hostPlatform");
                rpc=state.optBoolean("directRPC");independent=state.optBoolean("independentInput");
                push=state.optBoolean("mediaPush");switchable=state.optBoolean("switchesVideoWindow");backgroundHold=state.optBoolean("backgroundHold");
                peer.accept(state.getString("peerAnswer"));
                phase="ice";
                if(card!=null&&card.active()){
                    checking=true;
                    signalling.execute(()->{
                        try{
                            while(checking&&!pending.cancelled&&card.valid(sampleId)){
                                String sample=peer.connectionProgress();
                                if(checking)card.sample(sampleId,sample,false);
                                Thread.sleep(350);
                            }
                        }catch(InterruptedException interrupted){Thread.currentThread().interrupt();}
                    });
                }
                if(trickle)signalling.execute(()->{
                    for(int delay:new int[]{0,80,150,250,400,650,900}){
                        try{
                            Thread.sleep(delay);
                            String sent=peer.candidateBatch();
                            if(pending.cancelled||sent.isEmpty()||!device.equals(host.deviceId()))return;
                            JSONObject reply=host.handle("remote",Main.obj("peerCandidates",Main.obj("_0",id,"_1",sent)));
                            peer.applyBatch(reply.getString("peerUpdates"));
                            if(peer.exchangeDone(sent))return;
                        }catch(InterruptedException e){Thread.currentThread().interrupt();return;}
                        catch(Exception ignored){ }
                    }
                });
                if(!peer.viewerReady(6000))throw new IOException("无法建立直连");
                pending.check();
                checking=false;
                if(card!=null&&card.valid(sampleId))card.sample(sampleId,peer.connectionProgress(),false);
                if(trace!=null){trace.mark("pair",peer.firstPairAge());trace.mark("channel");}
                if("macos".equals(platform)&&state.optBoolean("remoteMicrophone")){
                    try{
                        peer.openMic();mic=true;
                        signalling.execute(()->{
                            try{
                                for(int i=0;i<50&&!peer.micReady();i++)Thread.sleep(60);
                                if(!peer.micReady()||!device.equals(host.deviceId()))return;
                                byte[] key=SkyWire.packet(SkyWire.IDENTIFY,SkyWire.identity(ctx,device));
                                peer.sendMic(key);Thread.sleep(180);
                                if(peer.micReady())peer.sendMic(key);
                            }catch(Exception ignored){}
                        });
                    }catch(Exception ignored){}
                }
                if(independent)try{peer.openInput();}catch(Exception ignored){}
            }catch(Exception e){
                if(!pending.cancelled){
                    checking=false;
                    if("ice".equals(phase)){
                        reason=peer.failureCategory();
                        if(card!=null&&card.valid(sampleId))card.sample(sampleId,peer.connectionProgress(),true);
                    }
                    result(phase);
                }
                peer.close();
                throw e;
            }
        }
    }
    private CompletableFuture<Link> negotiating;
    private Pending pending;
    private long directOnlyUntil;
    private HostClient negotiatingHost;
    private Future<Long> renewal;
    private volatile Link active;
    peer.Link microphone(HostClient host){
        Link l=active;
        return holdTicket==null&&l!=null&&l.host==host&&l.mic&&l.device.equals(host.deviceId())?l.peer:null;
    }
    private volatile String path="服务器转发";
    String path(){return path;}
    void prepare(Main context,HostClient host){
        if((active!=null&&active.host!=host)||(negotiating!=null&&negotiatingHost!=host))close();
        if(channel!=null||negotiating!=null||SystemClock.elapsedRealtime()<retryAt)return;
        negotiate(context,host,false,null);
    }

    // Window metadata is already authenticated. Carry only transport flags
    // to one selection. Never reuse a frame, authorization or window list.
    static final class Capabilities {
        final HostClient host;
        final String device;
        final long network,started;
        final JSONObject flags=new JSONObject();
        Capabilities(HostClient host,long network,long started,JSONObject state)throws Exception{
            this.host=host;device=host.deviceId();this.network=network;this.started=started;
            for(String key:new String[]{"hostPlatform","desktopBuild","supportsPeer","trickleV1","supportsVideo","displayVideo"})
                if(state.has(key))flags.put(key,state.get(key));
        }
        boolean matches(HostClient current,long path,long now){
            return host==current&&!device.isEmpty()&&device.equals(current.deviceId())&&network==path
                &&now>=started&&now-started<5000&&flags.optBoolean("supportsPeer");
        }
    }

    // Called on the serial video worker. Gather only local candidates while
    // status is in flight. Do not send an offer or start the exchange clock
    // until the paired host has confirmed the transport it can use.
    boolean discover(Main ctx,HostClient host,PreviewRequest preview,OpeningTrace trace,String win,Capabilities hint)throws Exception{
        final long start=SystemClock.elapsedRealtime(),path=ctx.routeRevision;
        final String device=host.deviceId(),preference=ConnectionPreference.selected(ctx).value;
        if(holdTicket!=null){
            try{
                if(active!=null&&active.host==host&&active.device.equals(device)&&holdPath==path
                        &&start<holdUntil&&inbox!=null){
                    JSONObject lease=Main.obj("peerLease",Main.obj("_0",holdTicket));
                    JSONObject state=host.handle("remote",lease,preview);
                    if(!preview.cancelled()&&ctx.host==host&&ctx.routeRevision==path&&device.equals(host.deviceId())
                            &&SystemClock.elapsedRealtime()<holdUntil&&state.optBoolean("supportsVideo")){
                        leaseAt=start;renewAt=start+5000;
                        preview.hostMode.observe(active.platform,true);
                        if(trace!=null)trace.observe(state);
                        holdTicket=null;
                        return true;
                    }
                }
            }catch(HostClient.AccessDenied|HostClient.UpgradeRequired denied){throw denied;}
            catch(Exception stale){ /* Reconnect with a fresh offer and normal authorization. */ }
            finally{if(holdTicket!=null)close();}
            if(preview.cancelled()||ctx.host!=host||ctx.routeRevision!=path)throw new InterruptedIOException();
        }
        boolean recent=hint!=null&&hint.matches(host,path,start);
        Pending local=null;
        if(!recent&&!device.isEmpty()&&channel==null&&negotiating==null&&failures==0&&start>=retryAt){
            local=new Pending();
            preview.onCancel(local::discardPreparation);
            local.gather(preference);
        }
        try{
            JSONObject caps=recent?hint.flags:host.handle("remote",Main.obj("status",Main.obj()),preview);
            if(preview.cancelled()||ctx.host!=host||!device.equals(host.deviceId())||ctx.routeRevision!=path)
                throw new InterruptedIOException("画面请求已变化");
            if(trace!=null)trace.observe(caps);
            observeCapabilities(host,caps);
            preview.hostMode.observe(caps.optString("hostPlatform"),caps.optBoolean("supportsPeer"));
            boolean use=preview.hostMode.canConnect()||(caps.optBoolean("supportsPeer")&&caps.optBoolean("supportsVideo")
                        &&(!Main.isDisplay(win)||caps.optBoolean("displayVideo")));
            if(use&&local!=null&&SystemClock.elapsedRealtime()-start<10000
                    &&preference.equals(ConnectionPreference.selected(ctx).value)&&local.claim()){
                negotiate(ctx,host,false,local);
            }
            return use;
        }finally{if(local!=null)local.discardPreparation();}
    }
    private void negotiate(Main context,HostClient host,boolean replacing,Pending local){
        String preference=ConnectionPreference.selected(context).value;
        Context ctx=context.getApplicationContext();
        negotiatingHost=host;
        // Only the first attempt gets an exclusive window. A retry must not freeze relay playback.
        if(!replacing&&failures==0){
            path="正在尝试直连";
            directOnlyUntil=SystemClock.elapsedRealtime()+1600;
        }
        boolean retry=failures>0, trickle=trickleHost==host;
        OpeningTrace trace=replacing?null:context.opening;
        if(trace!=null)trace.attempt();
        Pending attempt=local!=null?local:new Pending();
        pending=attempt;
        negotiating=CompletableFuture.supplyAsync(()->{
            try{return new Link(ctx,host,retry,preference,trickle,trace,attempt);}catch(Exception e){throw new CompletionException(e);}
        },signalling);
        // Wake a pending fallback read only for a usable connection or a
        // definitive refusal. A failed ICE check must not interrupt relay video.
        negotiating.whenComplete((link,error)->{
            if(error instanceof CompletionException)error=error.getCause();
            if(link!=null||error instanceof HostClient.AccessDenied||error instanceof HostClient.UpgradeRequired)
                attempt.interruptRelay.complete(null);
        });
    }
    private long leaseAt,renewAt,renewDeadline,retryAt,frameDeadline;
    private boolean push,switchable,inputStarted;
    private String window,selection;
    boolean negotiating(){return negotiating!=null;}
    boolean stillPeer(){return channel!=null&&!push;}
    boolean lastDirect(){return channel!=null&&path.startsWith("P2P");}
    long packetAge(){return channel==null?-1:channel.firstPacketAge();}
    boolean meshActive(){
        Link link=active;
        if(link==null)return false;
        try{
            JSONObject mesh=new JSONObject(link.peer.connectionProgress()).optJSONObject("mesh");
            return mesh!=null&&mesh.optInt("phase",0)==4;
        }catch(Exception ignored){return false;}
    }
    boolean streaming(){return push&&window!=null;}
    private volatile boolean adapted;
    private int failures;
    private int recoveries;
    private String chosenQuality="auto";
    private JSONObject readFrame(String quality,String target)throws Exception{
        boolean changed=!target.equals(window)||!quality.equals(chosenQuality);
        if(changed){adapted=false;recoveries=0;}
        boolean responsive=quality.equals("responsive");
        boolean automatic=quality.equals("auto");
        boolean windows="windows".equals(active.platform);
        // A metered Mac stream starts compact (1280px) but can still use
        // the 960px priority profile after sustained decoder pressure.
        boolean canReduce=responsive||automatic;
        boolean ease=!changed&&switchable&&canReduce&&!adapted&&meter.overloaded();
        boolean restore=!changed&&!responsive&&adapted&&switchable&&recoveries<2&&meter.recovered();
        if(changed||ease||restore){
            if(ease||restore){
                adapted=ease;
                if(restore)recoveries++;
                meter.reset();
            }
            if(window!=null&&!switchable)throw new IOException("电脑需要重新建立视频连接");
            selection=switchable?UUID.randomUUID().toString():null;
            // Always keep direct capture unpaced. The Windows encoder already
            // understands the 960px profile over ICE; it does not change transport.
            boolean compact=quality.equals("smooth")||adapted||automatic&&active.compact;
            String wireQuality=windows&&adapted&&(responsive||active.compact)?"relay-low":
                    responsive?"smooth":quality;
            JSONObject pick=Main.obj("mediaWindow",target,"compactVideo",compact,"quality",wireQuality);
            if(responsive||automatic&&adapted)pick.put("prioritizeFrames",true);
            chosenQuality=quality;
            if(selection!=null)pick.put("selection",selection);
            if(inbox!=null)inbox.select(selection);
            else inbox=new LiveFrames(channel,selection,meter);
            channel.send(pick.toString().getBytes(UTF_8));
            window=target;frameDeadline=SystemClock.elapsedRealtime()+5000;
        }
        JSONObject state=inbox.next();
        if(state!=null){
            frameDeadline=SystemClock.elapsedRealtime()+4000;
            return state;
        }
        if(SystemClock.elapsedRealtime()>frameDeadline)throw new IOException("等待视频帧超时");
        return Main.obj("unchanged",true,"supportsVideo",true,"displayVideo",true);
    }
    private volatile String holdTicket;
    private long holdUntil,holdPath;
    boolean parked(){return holdTicket!=null;}

    // Owned by the serial video worker. Keep exactly one RTP reader but
    // drop its old selection and stop requesting pictures or renewing access.
    void pause(HostClient host,BackgroundConnection option,long at,long pathRevision){
        if(option.seconds==0||active==null||active.host!=host||!active.backgroundHold||!switchable
                ||!streaming()||inbox==null||negotiating!=null||!lastDirect()||holdTicket!=null
                ||SystemClock.elapsedRealtime()>=at+option.seconds*1000L){close();return;}
        holdTicket=UUID.randomUUID().toString();
        holdUntil=at+option.seconds*1000L;
        holdPath=pathRevision;
        canHandover=false;
        if(renewal!=null){renewal.cancel(true);renewal=null;}
        if(host.rpcLink==channel)host.rpcLink=null;
        inputRoute=null;inputStarted=false;rpcRegistered=false;
        inbox.pause(holdTicket);
        try{
            JSONObject pause=Main.obj("mediaWindow",window,"selection",holdTicket,"holdSeconds",option.seconds);
            channel.send(pause.toString().getBytes(UTF_8));
            window=null;
        }catch(Exception e){close();}
    }
    void close(){
        if(pending!=null){pending.cancel();pending=null;}
        negotiating=null;
        retire();
        negotiatingHost=null;directOnlyUntil=0;retryAt=0;failures=0;path="服务器转发";
    }
    private void retire(){
        holdTicket=null;
        canHandover=false;
        if(renewal!=null){renewal.cancel(true);renewal=null;}
        if(inbox!=null){inbox.close();inbox=null;}
        window=null;adapted=false;push=false;inputStarted=false;inputRoute=null;
        if(active!=null&&active.host.rpcLink==channel)active.host.rpcLink=null;
        if(channel!=null){channel.close();channel=null;}
        active=null;
    }
    private void fallback(){
        int count=Math.min(5,failures+1);
        close();failures=count;retryAt=SystemClock.elapsedRealtime()+new long[]{2000,6000,15000,30000,30000}[count-1];
    }
    // Retry a lease once on a short transport fault only. Access denial,
    // invalid responses and application refusals never enter this branch.
    private static long renew(Link link,long deadline)throws Exception{
        JSONObject lease=Main.obj("peerLease",Main.obj("_0",link.id));
        for(int attempt=0;;attempt++){
            long sent=SystemClock.elapsedRealtime();
            if(sent>=deadline||Thread.currentThread().isInterrupted()||!link.device.equals(link.host.deviceId()))
                throw new InterruptedIOException("直连续期已停止");
            try{link.host.handle("remote",lease);return sent;}
            catch(java.net.SocketTimeoutException|java.net.SocketException|java.net.UnknownHostException|EOFException lost){
                if(attempt!=0)throw lost;
                Thread.sleep(300);
            }
        }
    }
    private void maintain()throws Exception{
        long now=SystemClock.elapsedRealtime();
        if(renewal!=null&&renewal.isDone()){
            try{leaseAt=renewal.get();}
            catch(ExecutionException e){
                if(e.getCause() instanceof HostClient.AccessDenied)throw (HostClient.AccessDenied)e.getCause();
                if(e.getCause() instanceof HostClient.UpgradeRequired)throw (HostClient.UpgradeRequired)e.getCause();
                if(e.getCause() instanceof HostClient.Rejected){close();throw (HostClient.Rejected)e.getCause();}
                throw e;
            }
            renewal=null;renewAt=leaseAt+5000;
        }
        // Use the send time as a conservative bound on the host's grant.
        // Starting an early renewal must not age the current grant by 5s.
        if(now-leaseAt>=15000||renewal!=null&&now>=renewDeadline)
            throw new IOException("直连续期超时");
        if(renewal==null&&now>=renewAt){
            Link link=active;
            long deadline=Math.min(leaseAt+15000,now+8000);
            renewDeadline=deadline;
            renewal=signalling.submit(()->renew(link,deadline));
        }
    }
    boolean control(HostClient host,JSONObject action)throws Exception{
        InputRoute route=inputRoute;
        if(route==null||route.host!=host||action.getJSONObject("gesture").has("type"))return false;
        String result;
        try{result=route.input.submit(action.toString().getBytes(UTF_8));}
        catch(Exception ex){if(inputRoute==route)inputRoute=null;throw new IOException("未收到电脑的操作回执，请查看窗口后再试",ex);}
        if(result.startsWith("rejected:"))throw new IOException(result.substring(9));
        return result.isEmpty();
    }
    static JSONObject snapshot(String target)throws Exception{
        return WindowsPreview.mainDisplay(target)?Main.obj("screen",Main.obj()):Main.obj("window",Main.obj("_0",target));
    }
    private static JSONObject ordinary(JSONObject request,WindowsPreview mode)throws Exception{
        if(!mode.windows())return request;
        return snapshot(request.getJSONObject("videoWindow").getString("_0"));
    }
    JSONObject fetch(Main ctx,HostClient host,JSONObject request,PreviewRequest preview)throws Exception{
        WindowsPreview mode=preview.hostMode;
        // A failed receipt poisons this ordered input lane. Start a fresh peer
        // on the video worker, never replay the uncertain gesture.
        if(inputStarted&&inputRoute==null)close();
        prepare(ctx,host);
        // The initial grace period only delays relay. A standby started
        // shortly after the first offer must never stall a working channel.
        if(channel==null&&negotiating!=null&&!negotiating.isDone()&&SystemClock.elapsedRealtime()<directOnlyUntil)
            return Main.obj("unchanged",true,"supportsVideo",true,"displayVideo",true);
        if(negotiating!=null&&negotiating.isDone()){
            CompletableFuture<Link> done=negotiating;negotiating=null;pending=null;
            try{
                Link next=done.get();
                if(next.host!=host||!next.device.equals(host.deviceId())){
                    next.peer.close();close();throw new IOException("连接设备已变化");
                }
                if(active!=null){
                    retire();
                    if(ctx.opening!=null)ctx.opening.attempt();
                }
                active=next;directOnlyUntil=0;
                channel=active.peer;rpcRegistered=false;
                mode.observe(active.platform,true);
                push=mode.usePush(active.push);switchable=active.switchable;
                leaseAt=active.offerAt;
                long now=SystemClock.elapsedRealtime();
                renewAt=now-active.negotiationStarted>=3000?now:leaseAt+5000;
            }catch(ExecutionException e){
                if(e.getCause() instanceof HostClient.AccessDenied){close();throw (HostClient.AccessDenied)e.getCause();}
                if(e.getCause() instanceof HostClient.UpgradeRequired){close();throw (HostClient.UpgradeRequired)e.getCause();}
                // Negotiating a standby must never disconnect a healthy stream.
                if(channel==null)fallback();
            }
        }
        if(channel!=null)try{
            maintain();
            JSONObject state;
            if(push)state=readFrame(ctx.getPreferences(0).getString("remoteVideoQuality","auto"),request.getJSONObject("videoWindow").getString("_0"));
            else{
                channel.send(ordinary(request,mode).toString().getBytes(UTF_8));
                JSONObject reply=new JSONObject(new String(channel.read(3500),UTF_8));
                if(reply.has("rejected"))throw new HostClient.Rejected(reply.getJSONObject("rejected").getString("_0"));
                state=reply.getJSONObject("state").getJSONObject("_0");
            }
            if(state.has("frame")){
                active.result("direct");
                canHandover=push&&switchable&&trickleHost==host;
                if(push&&switchable&&active.rpc&&!rpcRegistered){
                    host.rpcLink=channel;rpcRegistered=true;
                }
                failures=0;
                path=push?"P2P 直连 · 视频流":"P2P 直连 · 逐帧";
                // Never reuse a channel with an ambiguous or late input acknowledgement.
                if(active.independent&&!inputStarted){
                    inputRoute=new InputRoute(host,channel);inputStarted=true;
                }
            }
            return state;
        }catch(HostClient.AccessDenied denied){close();throw denied;}
        catch(HostClient.UpgradeRequired required){close();throw required;}
        catch(HostClient.Rejected denied){throw denied;}
        catch(Exception e){
            OpeningTrace trace=ctx.opening;
            if(push&&trace!=null&&channel!=null)trace.mediaFailure(channel.captureFailed(),channel.firstPacketAge());
            if(active!=null)active.result("media");
            if(negotiating!=null){
                // A lost old path can fail before the standby becomes ready.
                // Keep the pending negotiation, with no replay of old input.
                retire();
                directOnlyUntil=SystemClock.elapsedRealtime()+1600;
                return Main.obj("unchanged",true,"supportsVideo",true,"displayVideo",true);
            }
            if(mode.retryStill(push)){
                // runMedia takes over the data channel. A fresh link is needed for screen/window.
                close();prepare(ctx,host);
                return Main.obj("unchanged",true,"supportsVideo",true,"displayVideo",true);
            }
            fallback();
        }
        path="服务器转发";
        if(ctx.opening!=null)ctx.opening.card.relay(2);
        try{
            JSONObject read=ordinary(request,mode);
            if(pending==null)return host.handle("remote",read,preview);
            JSONObject frame=preview.whileConnecting(pending.interruptRelay,signalling,
                    scope->host.handle("remote",read,scope));
            if(frame!=null)return frame;
            // The next poll will consume the completed negotiation. Keep the
            // caller's cursor and do not publish a late relay frame or a blank.
            return Main.obj("unchanged",true,"supportsVideo",true,"displayVideo",true);
        }
        catch(HostClient.RelayDenied denied){
            // A denied relay must not discard the full discovery retry.
            // Main keeps polling while a negotiation exists. Never retry
            // authorization failures, or loop after the second ICE failure.
            if(negotiating==null && failures==1 && channel==null){
                retryAt=0;
                prepare(ctx,host);
                path="正在重试直连";
            }
            if(negotiating!=null)directOnlyUntil=SystemClock.elapsedRealtime()+8000;
            throw denied;
        }
    }
}

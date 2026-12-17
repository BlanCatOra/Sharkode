package cn.sharkode.mobile;

import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.Intent;
import android.graphics.Color;
import android.net.Uri;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;
import org.json.JSONArray;
import org.json.JSONObject;

import java.io.File;
import java.util.Locale;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

import peer.Peer;

/** Embedded Tailscale node settings. Uses the same StationSheet rows as the rest of the app. */
final class TailnetSettings {
    static final String KEY_ENABLED="builtinTailnet",KEY_HOST="builtinTailnetHost";
    private static final String ON_TIP="内置节点通过应用内嵌虚拟网络接口加入 tailnet，不创建系统 VPN，也不需要安装 Tailscale App。\n\n节点可在 tailnet 管理后台移除；移除后连接会中断，需要重新登录。若手机同时运行系统 Tailscale，建议只保留一个启用。";
    private static final String OFF_TIP="内置 Tailscale 在应用内直接接入 tailnet，不创建系统 VPN。开启后，连接电脑时会通过内嵌虚拟网络接口直连同一 tailnet 的设备。\n\n首次启用需要登录 tailnet：可使用 Auth Key，或在浏览器中完成登录。Auth Key 只用于本次登录，不会保存。";
    private static final ExecutorService worker=Executors.newSingleThreadExecutor();
    private static final long POLL_MS=1000;
    private static Main observed;
    private static boolean observing,wasRunning;
    private static TextView summaryRow;
    private static Runnable sheetRefresh;
    private static final Runnable watch=new Runnable(){
        public void run(){
            Main app=observed;
            if(app==null||!observing||app.isDestroyed()||app.isFinishing())return;
            if(summaryRow!=null)refreshRow(app);
            if(sheetRefresh!=null)sheetRefresh.run();
            JSONObject status=status();
            boolean running=status.optBoolean("enabled")&&"Running".equals(status.optString("state"));
            if(running!=wasRunning){
                wasRunning=running;
                reconnect(app);
            }
            app.main.postDelayed(this,POLL_MS);
        }
    };

    private TailnetSettings(){}

    static String dir(Main app){return new File(app.getFilesDir(),"tailnet").getAbsolutePath();}

    static JSONObject status(){
        try{return new JSONObject(Peer.tailnetStatus());}
        catch(Exception e){return new JSONObject();}
    }

    static String summary(Main app){
        JSONObject status=status();
        boolean wanted=app.getPreferences(0).getBoolean(KEY_ENABLED,false);
        if(!status.optBoolean("enabled"))return wanted?"正在启动…":"未开启";
        String state=status.optString("state","");
        if("Running".equals(state)){
            String ip=status.optString("ip4");
            if(ip.isEmpty())ip=status.optString("ip6");
            return ip.isEmpty()?"已连接":"已连接 · "+ip;
        }
        if("NeedsLogin".equals(state))return "等待登录";
        if("NeedsMachineAuth".equals(state))return "等待管理员批准";
        if("Stopped".equals(state))return "已停止";
        if(!status.optString("error").isEmpty())return "连接异常";
        return "正在连接…";
    }

    private static String stateTitle(JSONObject status,boolean wanted){
        if(!status.optBoolean("enabled"))return wanted?"正在启动…":"未开启";
        String state=status.optString("state","");
        if("Running".equals(state))return "已连接";
        if("NeedsLogin".equals(state))return "等待登录";
        if("NeedsMachineAuth".equals(state))return "等待管理员批准";
        if("Stopped".equals(state))return "已停止";
        if("Starting".equals(state)||"NoState".equals(state)||state.isEmpty())return "正在连接…";
        return state;
    }

    private static String deviceHost(Main app){
        String saved=app.getPreferences(0).getString(KEY_HOST,"");
        if(!saved.isEmpty())return saved;
        String model=android.os.Build.MODEL==null?"":android.os.Build.MODEL;
        String clean=model.replaceAll("[^A-Za-z0-9]+","-").replaceAll("^-+|-+$","").toLowerCase(Locale.ROOT);
        String host=clean.isEmpty()?"sharkode-android":"sharkode-"+clean;
        if(host.length()>40)host=host.substring(0,40).replaceAll("-+$","");
        app.getPreferences(0).edit().putString(KEY_HOST,host).apply();
        return host;
    }

    private static void refreshRow(Main app){
        TextView row=summaryRow;
        if(row==null)return;
        String text="内置 Tailscale    "+summary(app);
        if(!text.contentEquals(row.getText()))row.setText(text);
    }

    static void resume(Main app){
        if(!app.getPreferences(0).getBoolean(KEY_ENABLED,false))return;
        final String dir=dir(app),host=deviceHost(app);
        worker.execute(()->{
            JSONObject status=status();
            if(status.optBoolean("enabled"))return;
            String error="";
            try{Peer.startTailnet(dir,host,"","");}
            catch(Exception failure){
                error=failure.getMessage()==null||failure.getMessage().isEmpty()?"无法启动内置 Tailscale":failure.getMessage();
            }
            final String failure=error;
            app.main.post(()->{
                if(!failure.isEmpty()){
                    app.getPreferences(0).edit().putBoolean(KEY_ENABLED,false).apply();
                    Toast.makeText(app,failure,Toast.LENGTH_LONG).show();
                }
                refreshRow(app);
                if(sheetRefresh!=null)sheetRefresh.run();
            });
        });
    }

    static void observe(Main app){
        boolean fresh=observed!=app;
        observed=app;observing=true;
        app.main.removeCallbacks(watch);
        if(fresh)wasRunning=false;
        else if(!wasRunning){
            JSONObject status=status();
            wasRunning=status.optBoolean("enabled")&&"Running".equals(status.optString("state"));
        }
        app.main.postDelayed(watch,300);
    }

    static void pause(Main app){
        observing=false;
        app.main.removeCallbacks(watch);
    }

    static void release(Main app){
        if(observed==app){
            observing=false;
            app.main.removeCallbacks(watch);
            summaryRow=null;
            sheetRefresh=null;
            observed=null;
        }
    }

    static void reconnect(Main app){
        app.video.execute(app.direct::close);
        if(app.watching())app.start();
    }

    static void show(Main app,TextView row){
        summaryRow=row;
        StationSheet sheet=new StationSheet(app,"内置 Tailscale");
        sheet.navigationPage("内置 Tailscale");
        LinearLayout main=sheet.group();
        Switch toggle=sheet.toggle(main,"使用内置 Tailscale",app.getPreferences(0).getBoolean(KEY_ENABLED,false)||status().optBoolean("enabled"));
        app.rowIcon(toggle,"tailnet",0xff343436);
        LinearLayout info=sheet.group();
        TextView state=sheet.action(info,"状态    未开启",0xff171719,()->{});
        TextView network=sheet.action(info,"Tailnet 名    —",0xff171719,()->{});
        TextView ipv4=sheet.action(info,"节点地址    —",0xff171719,()->{});
        TextView ipv6=sheet.action(info,"IPv6 地址    —",0xff171719,()->{});
        TextView device=sheet.action(info,"设备名称    —",0xff171719,()->{});
        TextView expiry=sheet.action(info,"到期时间    —",0xff171719,()->{});
        LinearLayout login=sheet.group();
        LinearLayout actions=sheet.group();
        sheet.action(actions,"退出登录并移除节点",0xffb63c34,()->StationSheet.confirm(app,"退出内置 Tailscale？","将停止内嵌节点并清除本机保存的节点状态，下次需要重新登录。正在使用内置 Tailscale 的连接会回退到其他线路。","退出登录",true,()->logout(app),null));
        TextView problem=app.text("",13);problem.setGravity(Gravity.START);problem.setPadding(app.dp(16),0,app.dp(16),app.dp(8));problem.setTextColor(0xffb63c34);
        sheet.body.addView(problem);
        TextView tip=app.text("",13);tip.setGravity(Gravity.START);tip.setPadding(app.dp(16),app.dp(12),app.dp(16),app.dp(16));
        sheet.body.addView(tip);
        final boolean[] syncing={false};
        final Runnable[] renderRef=new Runnable[1];
        final TextView openRow=sheet.action(login,"在浏览器中打开登录链接",0xff1476d9,()->openLogin(app));
        final TextView copyRow=sheet.action(login,"复制登录链接",0xff171719,()->copyLogin(app));
        final TextView keyRow=sheet.action(login,"使用 Auth Key 登录",0xff171719,()->askAuthKey(app,renderRef[0]));
        final TextView linkRow=sheet.action(login,"重新生成登录链接",0xff171719,()->launch(app,"",renderRef[0]));
        final Runnable render=new Runnable(){
            public void run(){
                JSONObject status=status();
                boolean wanted=app.getPreferences(0).getBoolean(KEY_ENABLED,false);
                boolean on=status.optBoolean("enabled")||wanted;
                String stateValue=status.optString("state","");
                boolean needsLogin="NeedsLogin".equals(stateValue);
                String loginUrl=status.optString("loginUrl");
                boolean hasLink=!loginUrl.isEmpty();
                syncing[0]=true;toggle.setChecked(on);syncing[0]=false;
                state.setText("状态    "+stateTitle(status,wanted));
                String tailnet=status.optString("tailnet");
                network.setVisibility(on?View.VISIBLE:View.GONE);network.setText("Tailnet 名    "+(tailnet.isEmpty()?"—":tailnet));
                String v4=status.optString("ip4"),v6=status.optString("ip6");
                info.setVisibility(on||!v4.isEmpty()||!v6.isEmpty()?View.VISIBLE:View.GONE);
                ipv4.setVisibility(v4.isEmpty()?View.GONE:View.VISIBLE);ipv4.setText("节点地址    "+v4);
                ipv6.setVisibility(v6.isEmpty()?View.GONE:View.VISIBLE);ipv6.setText("IPv6 地址    "+v6);
                String host=status.optString("hostname");
                if(host.isEmpty())host=app.getPreferences(0).getString(KEY_HOST,"");
                device.setVisibility(on?View.VISIBLE:View.GONE);device.setText("设备名称    "+(host.isEmpty()?"—":host));
                String expires=status.optString("keyExpiry");
                String expiryText=status.optBoolean("expired")?"已过期，请重新登录":expires.isEmpty()?"—":expires.length()>=10?expires.substring(0,10):expires;
                expiry.setVisibility(on?View.VISIBLE:View.GONE);expiry.setText("到期时间    "+expiryText);
                openRow.setVisibility(hasLink?View.VISIBLE:View.GONE);
                copyRow.setVisibility(hasLink?View.VISIBLE:View.GONE);
                keyRow.setVisibility(needsLogin?View.VISIBLE:View.GONE);
                linkRow.setVisibility(needsLogin?View.VISIBLE:View.GONE);
                login.setVisibility(hasLink||needsLogin?View.VISIBLE:View.GONE);
                StringBuilder issues=new StringBuilder();
                String error=status.optString("error");
                if(!error.isEmpty())issues.append(error);
                JSONArray health=status.optJSONArray("health");
                if(health!=null)for(int i=0;i<health.length();i++){
                    String item=health.optString(i,"");
                    if(item.isEmpty())continue;
                    if(issues.length()>0)issues.append('\n');
                    issues.append(item);
                }
                problem.setVisibility(issues.length()>0?View.VISIBLE:View.GONE);problem.setText(issues.toString());
                actions.setVisibility(on?View.VISIBLE:View.GONE);
                tip.setText(on?ON_TIP:OFF_TIP);
                refreshRow(app);
            }
        };
        renderRef[0]=render;
        toggle.setOnCheckedChangeListener((v,checked)->{
            if(syncing[0])return;
            if(checked){
                syncing[0]=true;toggle.setChecked(false);syncing[0]=false;
                if(new File(dir(app),"tailscaled.state").exists())launch(app,"",render);
                else activate(app,render);
            }else{
                syncing[0]=true;toggle.setChecked(true);syncing[0]=false;
                StationSheet.confirm(app,"关闭内置 Tailscale？","关闭后内嵌虚拟网卡会下线，正在使用内置 Tailscale 建立的连接会回退到其他线路。节点登录状态会保留，可随时重新开启。","关闭",true,()->disable(app,render),render::run);
            }
        });
        sheetRefresh=render;
        sheet.setOnDismissListener(d->{
            if(sheetRefresh==render)sheetRefresh=null;
            refreshRow(app);
        });
        render.run();
        sheet.show();
    }

    private static void activate(Main app,Runnable after){
        StationSheet picker=new StationSheet(app,"启用内置 Tailscale");
        picker.navigationPage("启用内置 Tailscale");
        LinearLayout group=picker.group();
        picker.action(group,"使用 Auth Key 登录",Color.BLACK,()->{picker.dismiss();askAuthKey(app,after);});
        picker.action(group,"浏览器登录",Color.BLACK,()->{picker.dismiss();launch(app,"",after);});
        TextView hint=app.text("Auth Key 在 tailnet 管理后台创建。它只用于本次登录，不会保存到设置，也不会发送给 Sharkode 服务器。\n\n浏览器登录会生成一次性登录链接，完成授权后自动连接。",13);
        hint.setGravity(Gravity.START);
        hint.setPadding(app.dp(16),app.dp(12),app.dp(16),app.dp(16));
        picker.body.addView(hint);
        picker.show();
    }

    private static void askAuthKey(Main app,Runnable after){
        StationSheet edit=new StationSheet(app,"Auth Key 登录");
        TextView hint=app.text("粘贴 tailnet 管理后台生成的 Auth Key。它只用于本次登录，不会保存。",13);
        hint.setGravity(Gravity.START);
        hint.setPadding(app.dp(16),app.dp(4),app.dp(16),app.dp(10));
        edit.body.addView(hint);
        EditText field=app.field(edit.body,"tskey-auth-…",InputType.TYPE_CLASS_TEXT|InputType.TYPE_TEXT_VARIATION_PASSWORD);
        field.setSingleLine(true);
        field.setImeOptions(EditorInfo.IME_ACTION_DONE);
        field.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO);
        final Runnable submit=()->{
            String key=field.getText().toString().trim();
            if(key.isEmpty()){field.setError("请输入 Auth Key");return;}
            edit.dismiss();
            launch(app,key,after);
        };
        edit.done.setText("登录");
        edit.done.setOnClickListener(v->submit.run());
        field.setOnEditorActionListener((v,actionId,event)->{
            if(actionId==EditorInfo.IME_ACTION_DONE){submit.run();return true;}
            return false;
        });
        edit.show();
    }

    private static void launch(Main app,String authKey,Runnable after){
        String dir=dir(app),host=deviceHost(app);
        app.getPreferences(0).edit().putBoolean(KEY_ENABLED,true).putString(KEY_HOST,host).apply();
        worker.execute(()->{
            boolean started=false;
            String message="无法启动内置 Tailscale";
            try{Peer.startTailnet(dir,host,"",authKey);started=true;}
            catch(Exception error){if(error.getMessage()!=null&&!error.getMessage().isEmpty())message=error.getMessage();}
            final boolean ok=started;final String failure=message;
            app.main.post(()->{
                if(!ok){
                    app.getPreferences(0).edit().putBoolean(KEY_ENABLED,false).apply();
                    Toast.makeText(app,failure,Toast.LENGTH_LONG).show();
                }
                if(after!=null)after.run();
                refreshRow(app);
            });
        });
    }

    private static void disable(Main app,Runnable after){
        worker.execute(()->{
            try{Peer.stopTailnet();}catch(Exception ignored){}
            app.main.post(()->{
                app.getPreferences(0).edit().putBoolean(KEY_ENABLED,false).apply();
                wasRunning=false;
                if(after!=null)after.run();
                refreshRow(app);
                reconnect(app);
            });
        });
    }

    private static void logout(Main app){
        final String dir=dir(app);
        worker.execute(()->{
            String failure="";
            try{Peer.logoutTailnet();}
            catch(Exception error){
                try{Peer.stopTailnet();}catch(Exception ignored){}
                if(error.getMessage()!=null&&!error.getMessage().isEmpty())failure=error.getMessage();
                else failure="logout failed";
            }
            deleteTree(new File(dir));
            final boolean unconfirmed=!failure.isEmpty();
            app.main.post(()->{
                app.getPreferences(0).edit().putBoolean(KEY_ENABLED,false).apply();
                wasRunning=false;
                Toast.makeText(app,unconfirmed?"已清除本地节点状态，但未能通知 tailnet 服务器":"已退出内置 Tailscale",unconfirmed?Toast.LENGTH_LONG:Toast.LENGTH_SHORT).show();
                if(sheetRefresh!=null)sheetRefresh.run();
                refreshRow(app);
                reconnect(app);
            });
        });
    }

    private static void deleteTree(File file){
        if(file==null||!file.exists())return;
        File[] children=file.listFiles();
        if(children!=null)for(File child:children)deleteTree(child);
        file.delete();
    }

    private static void openLogin(Main app){
        String url=status().optString("loginUrl");
        if(url.isEmpty())return;
        try{app.startActivity(new Intent(Intent.ACTION_VIEW,Uri.parse(url)));}
        catch(Exception e){Toast.makeText(app,"未找到浏览器，可复制链接后手动打开",Toast.LENGTH_LONG).show();}
    }

    private static void copyLogin(Main app){
        String url=status().optString("loginUrl");
        if(url.isEmpty())return;
        app.getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("Sharkode",url));
        Toast.makeText(app,"已复制登录链接",Toast.LENGTH_SHORT).show();
    }
}
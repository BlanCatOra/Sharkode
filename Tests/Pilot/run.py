"""Exercise the lab with synthetic replies. No external network, user config or credentials."""
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
import json,threading,subprocess,base64,struct
from pathlib import Path
import os, sys, tempfile, uuid, plistlib, time
os.chdir(Path(__file__).resolve().parents[2])
dest = Path("build/pilot-live")
binary = dest / "check"
subprocess.run(["bash", "Experiments/Pilot/Tasks/build.sh"], check=True)
sandbox = tempfile.TemporaryDirectory(prefix='PilotCheck-')
token = uuid.uuid4().hex[:10]
app = Path(sandbox.name).resolve()/("Quartz"+token+".app")
home=app/'Contents'
(home/'MacOS').mkdir(parents=True)
loc = home/'Resources'/'zh-Hans.lproj'
loc.mkdir(parents=True)
(home/'Info.plist').write_bytes(plistlib.dumps(dict(CFBundleIdentifier="cn.sharkode.probe.x"+token,CFBundlePackageType='APPL',CFBundleExecutable='Probe',CFBundleName='Quartz'+token,CFBundleDevelopmentRegion='en')))
(loc/'InfoPlist.strings').write_bytes(plistlib.dumps({'CFBundleDisplayName':'云窗'+token}))
subprocess.run(['swiftc','Tests/Pilot/ProbeApp.swift','-o',home/'MacOS'/'Probe'],check=True)
subprocess.run(['codesign','--force','--sign','-',app],check=True)
os.environ['PILOT_PROBE_PATH'] = str(app)
os.environ['PILOT_PROBE_NAME'] = "云窗"+token
class Mock(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path=='/gemini-live':
            from gemini_fixture import live_session
            return live_session(self)
        if self.path=='/v1/pilot/speech/live':
            from speech_fixture import speech
            return speech(self)
        assert self.path == "/ping"
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b'pong')
    def do_POST(self):
        assert self.headers['Authorization']=='Bearer mock-credential'
        data=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
        assert data['model'].startswith('fixture-') or (data['model']=='deepseek-flash')
        if data['model']=='deepseek-flash':
            if 'reasoning_effort' in data or 'reasoning' in data:
                assert data.get('reasoning_effort')=='low' or data.get('reasoning')=={'effort':'low'}
                self.send_response(422)
                self.end_headers()
                return
            data['model']='fixture-loop-fallback'
        assert self.path in ['/v1/chat/completions','/v1/responses']
        chat=self.path.endswith('completions')
        content=data['messages' if chat else 'input'][0]['content']
        assert 'mock-credential' not in json.dumps(data)
        answer='OK'
        prompt = content if isinstance(content, str) else content[0]['text']
        assert len(data['messages' if chat else 'input']) == 1
        if data['model']=='fixture-deck':
            assert len(content) == 2 and '给我换到右边区域的下一项' in prompt
            image = content[1]['image_url']
            url = image['url'] if chat else image
            if '左右两张完整窗口' in prompt:
                assert url.startswith('data:image/jpeg') and '滚动窗口高度的70%' in prompt
                action,value='observed','右侧红色卡片换成蓝色卡片'
            elif '不要再征求许可' in prompt:
                assert url.startswith('data:image/png')
                action,value='scroll','down,680,510,70'
            else: action,value='ask','是否继续执行？'
            answer=json.dumps(dict(action=action,value=value))
        elif data['model'].startswith('fixture-loop-'):
            items = json.loads(prompt.split('当前界面 ')[-1].splitlines()[0])
            ids = {item['label']: str(item['id']) for item in items}
            mode = data['model'][len('fixture-loop-'):]
            if mode in ('player','select'):
                row=next(item for item in items if item['label']=='夜航')
                action,value='click',str(row['id'])
                if mode=='player' and '这是标题' in prompt:
                    choice=next(it for it in items if it['role']=='visualPlay' and abs(it['center'][1]-row['center'][1])<12)
                    value=str(choice['id'])
            elif mode=='search':
                if '找到一条匹配结果' in ids: action,value='done','找到一条匹配结果'
                elif '本机已向搜索框输入' in prompt: action,value='key','return'
                elif '本机已从画面确认搜索框' in prompt: action,value='type','青岚'
                else: action,value='click',ids['查找']
            elif mode in ('delta','delta-invalid'):
                if '仅核对局部变化' in prompt:
                    action,value=('click','1') if mode=='delta-invalid' else ('observed','色块已变红')
                elif '左右两张完整窗口' in prompt:
                    assert mode=='delta-invalid'
                    action,value='observed','色块已变红'
                else: action,value='click','1'
            elif mode in ('ahead','discover','ask-path','no-discovery'):
                if '导航区 → 入口' in prompt or mode in ('ahead','no-discovery'):
                    action,value='click',ids['入口']
                elif mode=='ask-path':action,value='ask','入口在哪里？'
                else:action,value='explore',''
            elif mode=='layout':
                assert '调整当前窗口' in prompt and '高度减半' in prompt and '把刚才那个再往左一点' in prompt
                action,value='layoutFinal',[250,0,500,500]
            elif mode=='compound':
                assert '这是连续任务' in prompt
                if '入口' in ids:action,value='route',ids['入口']+'>=合集'
                elif '合集' in ids and '上次完成标记' not in prompt:action,value='done','合集'
                elif '合集' in ids:action,value='route',ids['合集']+'>查看详情>=详情已载入'
                else:
                    assert '详情已载入' in ids
                    action,value='done','详情已载入'
            elif mode.startswith('route-'):
                assert '普通导航首选 route' in prompt
                if '入口' in ids:
                    paths = {
                        'aliases': '合集|分组>详情|查看详情>=详细信息|详情已载入' if chat else '合集｜分组→详情｜查看详情＞＝详细信息｜详情已载入',
                        'miss': '分组|分类>查看详情>=详情已载入',
                        'danger': '合集>查看详情|发送',
                        'fourth': '合集>查看详情>详情已载入',
                        'broken': '合集>=详情已载入>查看详情',
                        'duplicate': '合集|选集>查看详情',
                        'replay': '合集>合集',
                        'final': '合集>查看详情',
                        'list': '合集>查看详情',
                        'list-gone': '合集>查看详情',
                    }
                    action,value='route',('入口' if not chat and mode=='route-aliases' else ids['入口'])+'>'+paths[mode[6:]]
                elif mode in ('route-miss','route-duplicate'):
                    assert '合集' in ids and '后续目标无法唯一核对' in prompt
                    action,value='ask','请指定分组'
                elif mode in ('route-list','route-list-gone'):
                    assert '详情已载入' in ids and '详情正文' in ids
                    action,value='done','详情已载入、详情正文'
                elif mode=='route-replay':
                    assert '查看详情' in ids
                    action,value='ask','已停止'
                else:
                    assert mode=='route-final' and '详情已载入' in ids
                    action,value='expect','详情已载入'
            elif mode.startswith('bench-'):
                print("BENCH request", mode, flush=True)
                if mode in ("bench-three","bench-moved"): time.sleep(.35)
                if '入口' in ids:action,value='click',ids['入口']
                else:
                    if mode=='bench-changing':
                        assert '已返回' in ids and '预期结果尚未核实' in prompt
                        action,value='ask','结果已变化'
                    else:
                        assert '详情已载入' in ids
                        action,value='done','详情已载入'
            elif mode in ('document','unreadable','invalid-after-write'):
                if mode=='invalid-after-write':
                    action,value=('type','今天晴天') if '已写' not in ids else ('unknown','')
                else:
                    assert '已写' not in ids
                    action,value='typeFinal','今天晴天。\n傍晚去散步。'
            elif mode.startswith('retarget-'):
                assert 'do-not-echo' not in prompt
                if '添加' in ids:
                    action,value='click',ids['添加']
                elif '新建表单' in ids:
                    assert mode in ('retarget-success','retarget-delayed','retarget-shortcut','retarget-route')
                    action,value='done','新建表单'
                elif '重新定位' in prompt:
                    assert list(ids)==['HTTP 接口'] and '点击「添加」' in prompt
                    assert '选择类型' in prompt.split('只读证据 ')[-1].splitlines()[0]
                    action,value={
                        'retarget-success': ('find','HTTP 接口'),
                        'retarget-route': ('find','HTTP 接口'),
                        'retarget-shortcut': ('find','HTTP 接口'),
                        'retarget-repeat': ('find','添加'),
                        'retarget-input': ('type','do-not-echo'),
                        'retarget-invalid': ('click','999999'),
                        'retarget-submit': ('find','发送'),
                        'retarget-changed': ('find','HTTP 接口'),
                    }[mode]
                elif mode=='retarget-shortcut':action,value='key','cmd+n'
                elif mode=='retarget-route':action,value='route','missing>do-not-echo'
                else:
                    assert mode!='retarget-delayed', 'the second button was only briefly missing'
                    action,value='click','999999'
            elif mode in ('verify','recheck'):
                if '添加' in ids:
                    action,value='click',ids['添加']
                else:
                    assert mode=='recheck' and '预期结果尚未核实' in prompt
                    action,value='done','选择类型'
            elif mode=='fallback':
                if '添加' in ids:action,value='click',ids['添加']
                else:action,value='done','选择类型'
            elif mode=='resume':
                assert ('应用已在前台' in prompt) == ('添加' in ids)
                if '添加' not in ids:action,value='done','选择类型'
                elif '刚才的完成标记' in prompt:action,value='find','添加'
                else:action,value='done','已打开'
            elif mode in ('numeric','pretty','repair','missing','permanent','after-action','unknown-proof','proof-only','proof-click'):
                assert 'do-not-echo' not in prompt
                if '仅核对结果' in prompt:
                    assert mode in ('after-action','unknown-proof','proof-only','proof-click') and '添加' not in ids
                    if mode in ('proof-only','unknown-proof'):action,value='done','选择类型'
                    else:action,value='click',ids['HTTP 接口']
                elif mode=='permanent' or (mode in ('after-action','unknown-proof') and '添加' not in ids):
                    action,value='script','do-not-echo'
                elif '添加' not in ids:
                    action,value='done','选择类型'
                elif mode=='repair' and '本次纠正' not in prompt:
                    action,value='unknown','do-not-echo'
                elif mode=='missing' and '本次纠正' not in prompt:
                    action,value='click','999999'
                else:
                    action,value='click',int(ids['添加'])
            elif mode=='lines':
                if '添加' in ids:action,value='click',ids['添加']
                else:action,value='ask','next'
            elif mode in ('slow','cancel-pending','truncated','stop-tail','heartbeat'):
                action,value='ask','next'
            elif mode=='lie':
                action,value='done','虚构结果'
            elif '200 pong' in ids and mode!='duplicate':
                action,value='done','200 pong'
            elif '添加' in ids:
                action,value='click',ids['添加']
            elif 'HTTP 接口' in ids:
                action,value='click',ids['HTTP 接口']
            elif '输入地址' in ids:
                action,value='type',prompt.split('填入 ')[-1].split('，再发')[0]
            elif '地址' in ids:
                action,value='click',ids['地址']
            else:
                action,value='click',ids['发送']
            answer=json.dumps(dict(action=action,value=value))
            if mode=='no-discovery':
                answer+='\n'+json.dumps(dict(action='find',value='合集'))+'\n'
            if mode.startswith('bench-') and action=='click':
                for title in ['合集','查看详情']:
                    answer+='\n'+json.dumps(dict(action='find',value=title))
                if mode=='bench-fourth':
                    answer+='\n'+json.dumps(dict(action='find',value='继续'))
                else:
                    prediction='done' if mode=='bench-valid' else 'expect'
                    answer+='\n'+json.dumps(dict(action=prediction,value='详情已载入'))
                answer+='\n'
            if mode=='retarget-delayed' and action=='click':
                answer+='\n'+json.dumps(dict(action='find',value='HTTP 接口'))+'\n'
            if mode.startswith('proof-') and '添加' not in ids and '仅核对结果' not in prompt:
                answer='do-not-echo'
            if mode=='pretty':
                answer='```json\n'+json.dumps(dict(action=action,value=value),indent=2)+'\n```'
            if mode in ('verify','recheck') and action=='click':
                answer+='\n'+json.dumps(dict(action='done',value='选择类型' if mode=='verify' else '虚构结果'))+'\n'
        elif data['model']=='fixture-scene':
            assert '应用候选 JSON' in prompt and '/Applications/' not in prompt
            candidates=json.loads(next(row for row in prompt.splitlines() if row.startswith('[{')))
            target=next(item['id'] for item in candidates if item['name'].startswith(('Quartz','云窗')))
            answer=json.dumps({'action':'open','value':target})
        elif data['model']=='fixture-missing-target':
            answer=json.dumps({'action':'click','value':'搜索'})
        elif data['model']=='fixture-browser':
            assert prompt.endswith("打开谷歌浏览器")
            answer=json.dumps({'action':'open','value':'Google Chrome'})
        else:
            assert prompt.endswith('把你好翻成英文打进去')
            assert '应用候选 JSON' not in prompt
        assert ('image_url' not in json.dumps(data) or data['model'] in ('fixture-deck','fixture-loop-delta','fixture-loop-delta-invalid','fixture-loop-player','fixture-loop-select')) and 'Sharkode' not in prompt
        if answer=='OK':answer=json.dumps({'action':'type','value':'Hello'} if data['model'] in ('fixture-live','fixture-terminal') else {'action':'execute','value':'bad'})
        def event(obj):return 'data: '+json.dumps(obj)+'\n\n'
        if chat:
            stream=''.join(event({'choices':[{'delta':{'content':c}}]}) for c in answer)+'data: [DONE]\n\n'
        else:
            stream=event({'type':'response.output_text.delta','delta':answer})+event({'type':'response.completed'})
        if not data['stream']:
            stream=json.dumps({'choices':[{'message':{'content':answer},'finish_reason':'stop'}]} if chat else {'output':[{'content':[{'type':'output_text','text':answer}]}]})
        self.send_response(200)
        self.send_header('Content-Type','text/event-stream' if data['stream'] else 'application/json')
        self.end_headers()
        if data['model']=='fixture-loop-stop-tail':
            self.wfile.write(event({'choices':[{'delta':{'content':answer},'finish_reason':'stop'}]}).encode())
            self.wfile.flush()
            time.sleep(3)
            return
        if data['model']=='fixture-loop-heartbeat':
            for _ in range(60):
                try:
                    self.wfile.write(b': checking\n\n')
                    self.wfile.flush()
                except OSError:
                    return
                time.sleep(.25)
            return
        if data['model']=='fixture-loop-ahead':
            self.wfile.write(event({'choices':[{'delta':{'content':answer+'\n'}}]}).encode())
            self.wfile.flush()
            time.sleep(1.2)
            return
        if data['model']=='fixture-loop-lines' and action=='click':
            # No HTTP terminal event until both native controls should have fired.
            for chunk in [answer[:9],answer[9:]+'\n',json.dumps(dict(action="find",value="HTTP 接口"))+'\n']:
                self.wfile.write(event({'choices':[{'delta':{'content':chunk}}]}).encode())
                self.wfile.flush()
            time.sleep(2)
            self.wfile.write(b'data: [DONE]\n\n')
            return
        if data["model"] in ("fixture-loop-slow","fixture-loop-cancel-pending","fixture-loop-truncated"):
            self.wfile.write(event({"choices":[{"delta":{"content":answer}}]}).encode())
            self.wfile.flush()
            if data["model"]=="fixture-loop-truncated":return
            if data["model"]=="fixture-loop-cancel-pending":
                time.sleep(4)
                return
            time.sleep(16.3)
            try:
                self.wfile.write(event({"choices":[{"delta":{},"finish_reason":"stop"}]}).encode())
                self.wfile.flush()
                time.sleep(0.4)
                self.wfile.write(b'data: [DONE]\r\n\r\n')
            except OSError:
                pass
            return
        self.wfile.write(stream.encode())
        if data['model']=='fixture-terminal':
            self.wfile.flush()
            time.sleep(3)
with ThreadingHTTPServer(('127.0.0.1',0),Mock) as server:
    threading.Thread(target=server.serve_forever,daemon=True).start()
    try:
        outcome=subprocess.run([binary,'http://127.0.0.1:'+str(server.server_port)],stdout=subprocess.PIPE,text=True,timeout=160)
        print(outcome.stdout,flush=True)
        outcome.check_returncode()
        assert 'PASS: local-only default' in outcome.stdout and 'PASS: dynamic controls' in outcome.stdout

    finally:
        server.shutdown()
        sandbox.cleanup()

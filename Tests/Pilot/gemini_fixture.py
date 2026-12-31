"""In-process loopback Gemini Live protocol fixture. No keys or captured media."""
import base64
import hashlib
import json
import struct


def live_session(handler):
    assert handler.headers.get('x-goog-api-key') == 'mock-live'
    assert 'Authorization' not in handler.headers and 'Cookie' not in handler.headers
    handler.connection.settimeout(10)
    key = handler.headers['Sec-WebSocket-Key']+'258EAFA5-E914-47DA-95CA-C5AB0DC85B11'
    handler.protocol_version = 'HTTP/1.1'
    handler.send_response(101)
    handler.send_header('Upgrade', 'websocket')
    handler.send_header('Connection', 'Upgrade')
    handler.send_header('Sec-WebSocket-Accept', base64.b64encode(hashlib.sha1(key.encode()).digest()).decode())
    handler.end_headers()
    handler.close_connection = True

    def receive():
        raw = bytearray()
        while True:
            op, size = handler.rfile.read(2)
            if op == 136:
                return None
            assert size & 128
            size &= 127
            if size == 126:
                size = struct.unpack('>H', handler.rfile.read(2))[0]
            elif size == 127:
                size = struct.unpack('>Q', handler.rfile.read(8))[0]
            assert size < 2_000_000
            mask = handler.rfile.read(4)
            raw.extend(b ^ mask[i % 4] for i, b in enumerate(handler.rfile.read(size)))
            if op & 128:
                return json.loads(raw)

    def send(obj, binary=False):
        raw = json.dumps(obj).encode()
        size = bytes([len(raw)]) if len(raw) <= 125 else b'\x7e'+struct.pack('>H',len(raw))
        handler.wfile.write(bytes([130 if binary else 129])+size+raw)
        handler.wfile.flush()

    setup = receive()['setup']
    assert setup['model']=='models/gemini-4-live'
    assert setup['generationConfig']['responseModalities']==['TEXT']
    assert 'outputAudioTranscription' not in setup and 'inputAudioTranscription' in setup
    assert 'mock-live' not in json.dumps(setup)
    assert {'open','find','act','check','say'} <= {x['name'] for x in setup['tools'][0]['functionDeclarations']}
    send({'setupComplete':{}}, True)
    media = {}
    while len(media)<2:
        media.update(receive()['realtimeInput'])
    assert media['audio']['mimeType']=='audio/pcm;rate=16000'
    assert base64.b64decode(media['audio']['data'])==b'\x05'*640
    assert media['video']['mimeType']=='image/jpeg'
    assert base64.b64decode(media['video']['data']).startswith(b'\xff\xd8')

    def call(id,name,**args):
        return dict(id=id,name=name,args=args)

    def reply(id):
        response = receive()['toolResponse']['functionResponses'][0]
        assert response['id']==id, response
        return response['response']

    send(dict(serverContent=dict(inputTranscription=dict(text='新建',finished=False))))
    first=call('a','act',action='click',value='添加')
    send(dict(toolCall=dict(functionCalls=[first,first,call('b','act',action='click',value='HTTP 接口')])),True)
    assert reply('a')['performed']
    assert reply('b')['performed']
    send(dict(toolCall=dict(functionCalls=[call('c','check',text='新建表单')])))
    assert reply('c')['visible']
    # Unexpected audio, associated transcript and hidden thoughts cannot become user-facing output.
    send(dict(serverContent=dict(modelTurn=dict(parts=[
        dict(inlineData=dict(mimeType='audio/pcm;rate=24000',data='AAABAA==')),
        dict(text='hidden',thought=True),dict(text='完成')]),outputTranscription=dict(text='ignored'))))
    send(dict(toolCall=dict(functionCalls=[dict(id='d',name='open',args={'name':'Slow'}),call('e','say',text='不要执行')])))
    # The injected opener sends another PCM frame when it begins, proving
    # that input continues even while an action is in flight.
    assert receive()['realtimeInput']['audio']
    send(dict(serverContent=dict(interrupted=True)))
    send(dict(toolCall=dict(functionCalls=[call('f','say',text='继续')])))
    assert reply('f')['ok']
    send(dict(serverContent=dict(turnComplete=True)))
    send(dict(toolCall=dict(functionCalls=[call('g','act',action='click',value='发送')])))
    assert 'error' in reply('g')
    send(dict(serverContent=dict(modelTurn=dict(parts=[dict(text='测试'),dict(text='通过')]),turnComplete=True)))
    assert receive() is None

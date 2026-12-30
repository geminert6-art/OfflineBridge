package org.offlinebridge.app;

import org.json.*;
import java.io.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.util.concurrent.atomic.AtomicBoolean;

/**
 * Essential native interface client for the exact authenticated local Go UI
 * server. No independent LAN protocol, arbitrary URL, redirect following,
 * debug endpoint or secret logging.
 */
final class LiteClient {
    private static final int MAX_RESPONSE=16<<20;
    private final String origin,cookie;

    LiteClient(String bootstrap)throws Exception{
        origin=MainActivity.originOf(bootstrap);
        if(origin==null)throw new IOException("The local workspace address was invalid.");
        URI u=new URI(bootstrap);
        if(!"/".equals(u.getPath())||u.getQuery()==null||!u.getQuery().startsWith("open=")||u.getFragment()!=null)
            throw new IOException("The local workspace launch link was invalid.");
        HttpURLConnection connection=connect(bootstrap,"GET");
        try{
            if(connection.getResponseCode()!=303)throw new IOException("The local workspace launch expired. Reopen it.");
            String location=connection.getHeaderField("Location");
            if(!"/".equals(location))throw new IOException("The local workspace returned an unexpected redirect.");
            String set=connection.getHeaderField("Set-Cookie");
            if(set==null||!set.toLowerCase(java.util.Locale.ROOT).contains("httponly")
                    ||!set.toLowerCase(java.util.Locale.ROOT).contains("samesite=strict"))
                throw new IOException("The local workspace did not issue a secure session.");
            String candidate=set.split(";",2)[0];
            String expectedName="ob_session_"+origin.substring("http://".length()).replace(':','_');
            int equals=candidate.indexOf('=');
            if(equals<1||!expectedName.equals(candidate.substring(0,equals))
                    ||!candidate.substring(equals+1).matches("[A-Za-z0-9_-]{16,256}"))
                throw new IOException("The local workspace session was invalid.");
            cookie=candidate;
        }finally{connection.disconnect();}
    }
    private HttpURLConnection connect(String url,String method)throws Exception{
        if(!origin.equals(MainActivity.originOf(url)))throw new IOException("Blocked nonlocal workspace address.");
        HttpURLConnection c=(HttpURLConnection)new URL(url).openConnection(java.net.Proxy.NO_PROXY);
        c.setInstanceFollowRedirects(false);
        c.setUseCaches(false);
        c.setConnectTimeout(7000);
        LocalActionDeadline.configure(c,null);
        c.setRequestMethod(method);
        return c;
    }
    private HttpURLConnection request(String path,String method)throws Exception{
        if(!path.equals("/api/state?view=compact")&&!path.equals("/api/action")&&!path.startsWith("/api/stage?"))
            throw new IOException("Unsupported local workspace action.");
        HttpURLConnection c=connect(origin+path,method);
        c.setRequestProperty("Cookie",cookie);
        c.setRequestProperty("Cache-Control","no-store");
        if(!"GET".equals(method))c.setRequestProperty("Origin",origin);
        return c;
    }
    private static String bounded(InputStream in,int maximum)throws IOException{
        if(in==null)return "";
        try(InputStream stream=in;ByteArrayOutputStream out=new ByteArrayOutputStream()){
            byte[] buffer=new byte[8192];int n;
            while((n=stream.read(buffer))>=0){
                if(out.size()>maximum-n)throw new IOException("The local workspace response was too large.");
                out.write(buffer,0,n);
            }
            return new String(out.toByteArray(),StandardCharsets.UTF_8);
        }
    }
    private Object responseValue(HttpURLConnection c)throws Exception{
        try{
            int status=c.getResponseCode();
            boolean ok=status>=200&&status<300;
            String body=bounded(ok?c.getInputStream():c.getErrorStream(),ok?MAX_RESPONSE:64<<10);
            Object parsed;
            try{parsed=new JSONTokener(body).nextValue();}catch(JSONException e){
                throw new IOException(ok?"The local workspace returned unreadable data.":"The local workspace could not complete the request.");
            }
            if(ok&&parsed instanceof JSONArray)return parsed;if(ok&&parsed==JSONObject.NULL)return parsed;
            if(!(parsed instanceof JSONObject))throw new IOException("The local workspace returned an unexpected response.");JSONObject value=(JSONObject)parsed;
            if(!ok||value.has("error")||value.optBoolean("ok",true)==false){
                Object error=value.opt("error");
                String message=error instanceof JSONObject?((JSONObject)error).optString("message",""):error==null?value.optString("message",""):String.valueOf(error);
                if(status==401||status==403) {
                    if(message.isEmpty())message="The local session or action is not authorized. Reopen OfflineBridge.";
                }
                if(value.has("partial"))message+=" Some reviewed changes may already have completed. Compare the current files before retrying.";
                throw new IOException(safeMessage(message.isEmpty()?"The local workspace could not complete the request.":message));
            }
            return value;
        }finally{c.disconnect();}
    }
    private JSONObject response(HttpURLConnection c)throws Exception{Object value=responseValue(c);if(!(value instanceof JSONObject))throw new IOException("The local workspace returned an unexpected object.");return (JSONObject)value;}
    static String safeMessage(String input){
        if(input==null||input.isEmpty())return "The local workspace could not complete this action.";
        String stripped=input.replaceAll("open=[A-Za-z0-9_-]+","open=[redacted]");
        if(stripped.contains("content://")||stripped.contains("/data/user/")||stripped.contains("/data/data/"))
            return "Android could not access the selected local storage.";
        StringBuilder out=new StringBuilder();
        stripped.codePoints().limit(isLimitMessage(stripped)?900:230).forEach(cp->{if(cp=='\n'||cp=='\t')out.append(' ');else if(!Character.isISOControl(cp)&&Character.getType(cp)!=Character.FORMAT)out.appendCodePoint(cp);});
        return out.toString().isEmpty()?"The local workspace could not complete this action.":out.toString();
    }
    static boolean isLimitMessage(String message){if(message==null)return false;String lower=message.toLowerCase(java.util.Locale.ROOT);return lower.contains("synchronization limit exceeded")||lower.contains("folder exceeds supported transfer limits")||lower.contains("folder contains too many entries");}
    JSONObject state()throws Exception{return response(request("/api/state?view=compact","GET"));}
    private HttpURLConnection actionRequest(JSONObject body)throws Exception{
        byte[] data=body.toString().getBytes(StandardCharsets.UTF_8);
        if(data.length>4<<20)throw new IOException("Local action exceeds its supported size.");
        HttpURLConnection c=request("/api/action","POST");
        LocalActionDeadline.configure(c,body.optString("action",""));
        c.setRequestProperty("Content-Type","application/json");
        c.setDoOutput(true);c.setFixedLengthStreamingMode(data.length);
        try(OutputStream out=c.getOutputStream()){out.write(data);}
        catch(Exception e){c.disconnect();throw e;}
        return c;
    }
    JSONObject action(JSONObject body)throws Exception{
        try{return response(actionRequest(body));}
        catch(SocketTimeoutException timeout){throw new IOException(LocalActionDeadline.timeoutMessage(body.optString("action","")),timeout);}
    }
    JSONArray actionArray(JSONObject body)throws Exception{Object result=responseValue(actionRequest(body));if(result instanceof JSONArray)return (JSONArray)result;if(result==JSONObject.NULL)return new JSONArray();if(result instanceof JSONObject&&((JSONObject)result).optJSONArray("versions")!=null)return ((JSONObject)result).getJSONArray("versions");throw new IOException("The local workspace returned an unexpected list.");}
    JSONObject stage(String name,long size,String group,InputStream input,AtomicBoolean cancel)throws Exception{
        SafeFiles.checkedRelative(name);
        if(size<0||size>SafeFiles.MAX_FILE_SIZE)throw new IOException("Selected file exceeds the supported size.");
        String path="/api/stage?name="+URLEncoder.encode(name,"UTF-8")+
                "&size="+size+"&group="+URLEncoder.encode(group,"UTF-8");
        HttpURLConnection c=request(path,"POST");
        c.setRequestProperty("Content-Type","application/octet-stream");
        c.setDoOutput(true);c.setFixedLengthStreamingMode(size);
        SafeFiles.Digest digest;
        try(OutputStream output=c.getOutputStream()){
            digest=SafeFiles.copy(input,output,size,cancel);
        }catch(Exception e){c.disconnect();throw e;}
        JSONObject stage=response(c);
        String id=stage.optString("id","");
        if(!id.matches("[A-Za-z0-9_-]{16,96}")||!name.equals(stage.optString("path"))||
                stage.optLong("size",-1)!=digest.size||!digest.sha256.equals(stage.optString("sha256"))){
            if(id.matches("[A-Za-z0-9_-]{16,96}")){
                try{action(new JSONObject().put("action","discardStage").put("id",id));}catch(Exception ignored){}
            }
            throw new IOException("Local staging did not verify the selected bytes.");
        }
        return stage;
    }
    void discard(String id){
        if(id!=null&&id.matches("[A-Za-z0-9_-]{16,96}"))try{
            action(new JSONObject().put("action","discardStage").put("id",id));
        }catch(Exception ignored){}
    }
}

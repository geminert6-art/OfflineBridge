package org.offlinebridge.app;

import android.content.Context;
import android.net.ConnectivityManager;
import android.net.LinkAddress;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.os.Build;
import java.net.*;
import java.util.*;

/**
 * Reads Android's own local-interface properties (no Wi-Fi scanning, SSID
 * access, location permission or network probes). Java supplies address
 * hints because unprivileged Go netlink enumeration may be restricted.
 */
final class NativeNetwork {
    private Network ownedBinding;

    private static boolean lanCaps(NetworkCapabilities c) {
        if(c==null||c.hasTransport(NetworkCapabilities.TRANSPORT_VPN))return false;
        return c.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                ||c.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)
                ||(Build.VERSION.SDK_INT>=35&&c.hasCapability(NetworkCapabilities.NET_CAPABILITY_LOCAL_NETWORK));
    }

    private static boolean localV4(InetAddress a) {
        return a instanceof Inet4Address&&!a.isLoopbackAddress()
                &&(a.isSiteLocalAddress()||a.isLinkLocalAddress());
    }
    private static boolean lanInterface(String name){
        if(name==null)return false;
        String n=name.toLowerCase(Locale.ROOT);
        return n.startsWith("wlan")||n.startsWith("swlan")||n.startsWith("eth")
                ||n.startsWith("en")||n.startsWith("ap")||n.startsWith("p2p")
                ||n.startsWith("rndis")||n.startsWith("usb");
    }

    String refresh(Context context){
        LinkedHashSet<String> addresses=new LinkedHashSet<>();
        ConnectivityManager manager=context.getSystemService(ConnectivityManager.class);
        Network selected=null;
        boolean vpn=false,defaultLan=false;
        try{
            Network active=manager.getActiveNetwork();
            NetworkCapabilities activeCaps=active==null?null:manager.getNetworkCapabilities(active);
            vpn=activeCaps!=null&&activeCaps.hasTransport(NetworkCapabilities.TRANSPORT_VPN);
            defaultLan=lanCaps(activeCaps);
            if(defaultLan)selected=active;
            for(Network network:manager.getAllNetworks()){
                NetworkCapabilities caps=manager.getNetworkCapabilities(network);
                if(!lanCaps(caps))continue;
                LinkProperties props=manager.getLinkProperties(network);
                boolean hasLocal=false;
                if(props!=null)for(LinkAddress link:props.getLinkAddresses()){
                    InetAddress a=link.getAddress();
                    if(localV4(a)){addresses.add(a.getHostAddress());hasLocal=true;}
                }
                if(selected==null&&hasLocal)selected=network;
            }
            // A local-only Wi-Fi network may not be Android's default when
            // cellular Internet is available. Prefer that existing LAN for
            // this app's sockets. Never bypass an active VPN or establish a
            // new network, and restore any binding we own when it disappears.
            Network desired=!vpn&&!defaultLan?selected:null;
            if(!Objects.equals(desired,ownedBinding)){
                Network current=manager.getBoundNetworkForProcess();
                if(current==null||Objects.equals(current,ownedBinding)){
                    if(manager.bindProcessToNetwork(desired))ownedBinding=desired;
                }
            }
        }catch(RuntimeException ignored){}
        // Hotspot owner and some OEMs don't expose the tethered interface as
        // a ConnectivityManager Network. Read only plausible local adapters.
        try{
            Enumeration<NetworkInterface> interfaces=NetworkInterface.getNetworkInterfaces();
            while(interfaces!=null&&interfaces.hasMoreElements()){
                NetworkInterface nic=interfaces.nextElement();
                if(!lanInterface(nic.getName())||!nic.isUp()||nic.isLoopback())continue;
                Enumeration<InetAddress> ips=nic.getInetAddresses();
                while(ips.hasMoreElements()){
                    InetAddress a=ips.nextElement();if(localV4(a))addresses.add(a.getHostAddress());
                }
            }
        }catch(SocketException|RuntimeException ignored){}
        List<String> bounded=new ArrayList<>(addresses);
        if(bounded.size()>16)bounded=bounded.subList(0,16);
        return String.join(",",bounded);
    }
    void close(Context context){
        if(ownedBinding==null)return;
        try{
            ConnectivityManager manager=context.getSystemService(ConnectivityManager.class);
            if(ownedBinding.equals(manager.getBoundNetworkForProcess()))manager.bindProcessToNetwork(null);
        }catch(RuntimeException ignored){}
        ownedBinding=null;
    }
}

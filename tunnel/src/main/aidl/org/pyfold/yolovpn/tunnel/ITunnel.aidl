package org.pyfold.yolovpn.tunnel;
import org.pyfold.yolovpn.tunnel.ITunnelWatcher;
interface ITunnel {
    String state();
    String flows();
    void clearFlows();
    String check();
    String guests(String server, String request);
    String bridges(String server);
    oneway void reload();
    void watch(ITunnelWatcher watcher);
    void unwatch(ITunnelWatcher watcher);
}

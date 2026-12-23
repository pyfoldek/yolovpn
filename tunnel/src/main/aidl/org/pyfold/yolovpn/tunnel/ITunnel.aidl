package org.pyfold.yolovpn.tunnel;
import org.pyfold.yolovpn.tunnel.ITunnelWatcher;
interface ITunnel {
    String state();
    String flows();
    void clearFlows();
    String check();
    oneway void reload();
    void watch(ITunnelWatcher watcher);
    void unwatch(ITunnelWatcher watcher);
}

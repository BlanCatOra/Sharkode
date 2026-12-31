package cn.sharkode.mobile;

// Run with -ea after compiling alongside PreviewRoute.java.
public final class RouteResume {
    public static void main(String[] args) {
        PreviewRoute<String> route = new PreviewRoute<>();
        route.initialize("cell");
        assert route.available("wifi") && !route.ready();
        // The paused callback must settle without waiting for delayed work.
        route.settle();
        assert route.ready() && !route.lost("cell");
        assert route.lost("wifi") && !route.settle() && route.offline();
        assert route.available("cell") && route.settle() && route.ready();
        assert !route.settle() && route.ready();
    }
}

package cn.sharkode.mobile;

/** A leftward swipe reveals the desktop to the right. */
final class DesktopSwipe {
    static String direction(float dx,float dy,int threshold){
        if(Math.max(Math.abs(dx),Math.abs(dy))<threshold)return "";
        if(Math.abs(dx)>Math.abs(dy))return dx<0?"→":"←";
        return dy<0?"↑":"↓";
    }
    static String windowsKey(String direction){
        if(direction.equals("↑"))return "Win|Tab";
        if(direction.equals("↓"))return "Win|d";
        return "Win|⌃|"+direction;
    }
}

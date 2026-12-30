import android.media.*;
import java.io.*;
import java.nio.file.*;
public class Play {
  public static void main(String[] a) throws Exception {
    byte[] b = Files.readAllBytes(Paths.get(a[0]));
    int rate = (b[24]&255)|(b[25]&255)<<8|(b[26]&255)<<16;
    int size = b.length-44;
    AudioTrack t = new AudioTrack(AudioManager.STREAM_MUSIC, rate, AudioFormat.CHANNEL_OUT_MONO, AudioFormat.ENCODING_PCM_16BIT, size, AudioTrack.MODE_STATIC);
    t.write(b, 44, size); t.play();
    Thread.sleep(size*1000L/2/rate+400);
    t.release(); System.out.println("played "+rate); System.exit(0);
  }
}

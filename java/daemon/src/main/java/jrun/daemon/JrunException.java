package jrun.daemon;

/** Error que se muestra al usuario tal cual, sin traza. */
final class JrunException extends RuntimeException {
    JrunException(String message) {
        super(message);
    }
}

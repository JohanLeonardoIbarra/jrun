package demo;

public class Main {
    public static void main(String[] args) {
        System.out.println(new Greeter().greet(args.length > 0 ? args[0] : "mundo"));
    }
}

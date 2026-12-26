package demo.app;

import demo.core.Limits;
import demo.core.Person;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;

@RestController
public class HelloController {
    private final PersonMapper mapper;
    private final String version;

    public HelloController(PersonMapper mapper, @Value("${demo.version}") String version) {
        this.mapper = mapper;
        this.version = version;
    }

    @GetMapping("/hello")
    public String hello(@RequestParam String name) {
        return "hola " + name + " v" + version + " max=" + Limits.MAX;
    }

    @GetMapping("/person")
    public PersonDto person() {
        return mapper.toDto(new Person("Ana", 30));
    }

    @GetMapping("/pid")
    public long pid() {
        return ProcessHandle.current().pid();
    }
}

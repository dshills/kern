#include <stdbool.h>
#include <stdint.h>

uint16_t *return_pointer(uint16_t *);
int16_t adjust(int16_t, uint16_t);
bool answer(bool);

static uint16_t value;

int8_t c_increment(int8_t x) { return x + 1; }

uint16_t *c_roundtrip(uint16_t v) {
    value = v;
    return return_pointer(&value);
}

void c_verify(uint16_t *p) {
    if (p != &value || adjust(-42, 3) != -39 || !answer(false) || answer(true)) {
        value = 0;
    }
}

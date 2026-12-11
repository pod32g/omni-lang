#include <stdio.h>
#include <stdint.h>
static int32_t mix(int32_t a, int32_t b) { return (a * 31 + b * 17) % 1009; }
int main(void) {
    int32_t acc = 0;
    for (int32_t i = 0; i < 3000; i++)
        for (int32_t j = 0; j < 3000; j++)
            acc = (acc + mix(i, j)) % 1000003;
    printf("%d\n", acc);
    return 0;
}

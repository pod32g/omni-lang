#include <stdio.h>
#include <stdint.h>
static int32_t steps(int32_t n) {
    int32_t count = 0;
    while (n != 1) { if (n % 2 == 0) n = n / 2; else n = 3 * n + 1; count++; }
    return count;
}
int main(void) {
    int32_t total = 0;
    for (int32_t i = 1; i < 100000; i++) total += steps(i);
    printf("%d\n", total);
    return 0;
}

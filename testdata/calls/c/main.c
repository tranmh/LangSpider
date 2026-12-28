#include <stdio.h>
#include "util.h"

#define TWICE(x) do { x; x; } while (0)

static int local(int a) { return a; }

typedef int (*callback)(int);

int run(callback cb) {
    cb(1);                /* a function pointer */
    printf("external");
    TWICE(local(2));
    undeclared(1);
    return util_sum(1, 2);
}

int main(void) {
    run(local);
    return local(3);
}

#include "util.h"

static int local(int a) { return a; }

int util_sum(int a, int b) {
    return local(a) + util_min(a, b);
}

import os.path

import pkg.models as models
from pkg import service
from pkg.service import Service, make


class Child(Service):
    def __init__(self):
        super().__init__()
        self.helper = models.Item()

    def go(self):
        self.stop()
        self.helper.save()

        def inner():
            make()
        inner()


def main(anything, typed: Service):
    c = Child()
    c.go()
    typed.stop()
    service.make()
    make().stop()
    anything.archive()
    anything.common()
    anything.get()
    os.path.join("a", "b")
    print("x")


if __name__ == "__main__":
    main(None, None)

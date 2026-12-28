<?php
declare(strict_types=1);

namespace Acme\Shop;

use Acme\Shop\Model\Item;
use Acme\Shop\Model\{Order, Price as Money};
use Acme\Shop\Contracts;
use Acme\Shop\Generated\Table;
use Acme\Shop\Missing;
use function Acme\Shop\format_price;
use const Acme\Shop\Config\LIMIT;
use Monolog\Logger;
use Symfony\Component\Console\Command\Command;
use Carbon\Carbon;
use Vendor\Lib\Deep\Thing;
use Exception;

#[Marker]
final class Cart extends Base implements Contracts\Countable
{
    use Discounts;

    public function add(Item $item, ?Coupon $coupon): Money
    {
        $x = new \Acme\Shop\Model\Tax();
        \Other\Pkg\Tool::run();
        if ($x instanceof namespace\Shipping) {
            return new self($x::class, static::class);
        }
        try {
            return CART::make(Order::OPEN);
        } catch (\RuntimeException $e) {
        }
        return format_price(1);
    }
}
